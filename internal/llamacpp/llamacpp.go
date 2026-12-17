// Package llamacpp runs a local language model for EdgeTAK's AI features:
// it downloads llama.cpp's ready-made llama-server (a pinned build, checked
// against its SHA-256), keeps the GGUF model files the admin adds, and
// supervises one llama-server process listening on 127.0.0.1 only, behind
// a random API key. EdgeTAK talks to it like any OpenAI-style server.
package llamacpp

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Build is the llama.cpp release EdgeTAK downloads (llama.cpp v1.1.0).
const Build = "b12774"

// DownloadBase is where llama.cpp publishes its builds (tests replace it).
var DownloadBase = "https://github.com/ggml-org/llama.cpp/releases/download/"

type asset struct{ name, sha256 string }

// The CPU builds of Build, with the SHA-256 GitHub lists for each.
var assets = map[string]asset{
	"linux/amd64":   {"llama-b12774-bin-ubuntu-x64.tar.gz", "ab5837cca2317cfb7ecb5f85b550934e7355cd9df74cdde6e106581457034dbb"},
	"linux/arm64":   {"llama-b12774-bin-ubuntu-arm64.tar.gz", "068e15b27cfaf2733855c313baad26fbce84952cbb770500e806073c41aa4214"},
	"windows/amd64": {"llama-b12774-bin-win-cpu-x64.zip", "44b70b20f3374eec3d16a002beceefef33cc3565678caeb3eea5f6cacba61836"},
	"windows/arm64": {"llama-b12774-bin-win-cpu-arm64.zip", "0ba8524390eee562ce196a5a901ea26cc4af1ea539b932fef0e91f4a5f7c8b3c"},
	"darwin/arm64":  {"llama-b12774-bin-macos-arm64.tar.gz", "70311c4751ed3221e63f47769327dd088d7400f76dcfb81c66ec843db165814d"},
	"darwin/amd64":  {"llama-b12774-bin-macos-x64.tar.gz", "0368e3dbdae70065a928c130aa235efc84090bb7817c3267998f00df4e6ed862"},
}

const (
	logLines     = 60
	maxFailures  = 3                // quick crashes in a row before giving up
	quickCrash   = 2 * time.Minute  // a run shorter than this counts as a failure
	readyTimeout = 30 * time.Minute // loading a big model from an SD card is slow
	// DiskMargin is the space left free after a model is saved, so EdgeTAK's
	// own files never fill the disk.
	DiskMargin int64 = 2 << 30
	// MaxModelSize is the largest model file accepted.
	MaxModelSize int64 = 128 << 30
)

// RunConfig is the model to serve; an empty Model stops the server.
type RunConfig struct {
	Model   string
	Threads int
	Context int
}

// Model is a GGUF file in the models folder.
type Model struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Progress is a running download.
type Progress struct {
	What  string `json:"what"` // "llama.cpp" or the model's file name
	URL   string `json:"url,omitempty"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// Status is what the AI page shows.
type Status struct {
	Supported   bool      `json:"supported"`
	Unsupported string    `json:"unsupported,omitempty"` // why not
	Platform    string    `json:"platform"`
	Build       string    `json:"build"`
	Installed   bool      `json:"installed"`
	Download    *Progress `json:"download,omitempty"`
	DownloadErr string    `json:"download_error,omitempty"`
	Model       string    `json:"model,omitempty"` // the model it serves (or loads)
	Running     bool      `json:"running"`
	Ready       bool      `json:"ready"`
	Started     time.Time `json:"started,omitempty"`
	Problem     string    `json:"problem,omitempty"` // why it isn't running, in plain words
	GaveUp      bool      `json:"gave_up,omitempty"` // stopped retrying after repeated crashes
	Restarts    int       `json:"restarts"`
	Log         []string  `json:"log"`
	Models      []Model   `json:"models"`
	CPUs        int       `json:"cpus"`
}

// Manager keeps llama.cpp and the models in Dir (<data>/llm).
type Manager struct {
	Dir  string
	Log  *slog.Logger
	HTTP *http.Client // downloads; nil = a default client

	mu       sync.Mutex
	want     RunConfig
	cmd      *exec.Cmd
	exited   chan struct{}
	started  time.Time
	running  RunConfig
	ready    bool
	port     int
	key      string
	lines    []string
	problem  string
	fails    int
	gaveUp   bool
	restarts int
	wake     chan struct{}
	stopping bool
	booted   bool // the first Set checked how the last run ended

	dl       *Progress
	dlErr    string
	dlCancel context.CancelFunc
}

// Platform is this system as llama.cpp's builds name it.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// Supported reports whether a ready-made llama-server can run here, and
// why not.
func Supported() (bool, string) {
	if _, ok := assets[Platform()]; !ok {
		return false, fmt.Sprintf("llama.cpp has no ready-made build for %s; run Ollama or llama.cpp on another computer and choose the OpenAI-style provider", Platform())
	}
	if runtime.GOOS == "linux" && !hasGlibc() {
		return false, "this system has no GNU C library (glibc), which llama.cpp's builds need (EdgeTAK's Docker image is like this); run Ollama or llama.cpp on another computer and choose the OpenAI-style provider"
	}
	return true, ""
}

func hasGlibc() bool {
	for _, p := range []string{"/lib64/ld-linux-x86-64.so.2", "/lib/ld-linux-aarch64.so.1", "/lib/x86_64-linux-gnu/libc.so.6", "/lib/aarch64-linux-gnu/libc.so.6", "/usr/lib/libc.so.6", "/usr/lib64/libc.so.6"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func (m *Manager) binDir() string    { return filepath.Join(m.Dir, "bin", Build) }
func (m *Manager) modelsDir() string { return filepath.Join(m.Dir, "models") }

// binary is the llama-server executable.
func (m *Manager) binary() string {
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(m.binDir(), name)
}

// Installed reports whether llama.cpp has been downloaded.
func (m *Manager) Installed() bool {
	_, err := os.Stat(m.binary())
	return err == nil
}

func (m *Manager) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 6 * time.Hour}
}

// ---- downloads ----

// begin claims the one download slot.
func (m *Manager) begin(p *Progress) (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dl != nil {
		return nil, fmt.Errorf("%s is downloading; wait for it or cancel it", m.dl.What)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.dl, m.dlErr, m.dlCancel = p, "", cancel
	return ctx, nil
}

func (m *Manager) finish(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil && !errors.Is(err, context.Canceled) {
		m.dlErr = m.dl.What + ": " + err.Error()
	}
	m.dl = nil
	if m.dlCancel != nil {
		m.dlCancel()
		m.dlCancel = nil
	}
}

// CancelDownload stops a running download.
func (m *Manager) CancelDownload() {
	m.mu.Lock()
	c := m.dlCancel
	m.mu.Unlock()
	if c != nil {
		c()
	}
}

type countWriter struct {
	m *Manager
	p *Progress
}

func (c countWriter) Write(b []byte) (int, error) {
	c.m.mu.Lock()
	c.p.Done += int64(len(b))
	c.m.mu.Unlock()
	return len(b), nil
}

// Install downloads llama.cpp in the background.
func (m *Manager) Install() error {
	if ok, why := Supported(); !ok {
		return errors.New(why)
	}
	a := assets[Platform()]
	ctx, err := m.begin(&Progress{What: "llama.cpp", URL: DownloadBase + Build + "/" + a.name})
	if err != nil {
		return err
	}
	go func() {
		err := m.install(ctx, a)
		if err == nil {
			m.Log.Info("llama.cpp downloaded", "build", Build)
			m.mu.Lock()
			m.problem, m.fails, m.gaveUp = "", 0, false
			m.mu.Unlock()
			m.kick()
		} else {
			m.Log.Warn("llama.cpp download failed", "err", err)
		}
		m.finish(err)
	}()
	return nil
}

func (m *Manager) install(ctx context.Context, a asset) error {
	if err := os.MkdirAll(filepath.Join(m.Dir, "bin"), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.Dir, ".llama-*.download")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	m.mu.Lock()
	p := m.dl
	m.mu.Unlock()
	if err := m.fetch(ctx, p.URL, p, 200<<20, tmp); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(h, tmp); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != a.sha256 {
		return fmt.Errorf("the download doesn't match llama.cpp's published checksum (got %s); try again", got[:12])
	}
	part := m.binDir() + ".part"
	os.RemoveAll(part)
	if err := os.MkdirAll(part, 0o750); err != nil {
		return err
	}
	if strings.HasSuffix(a.name, ".zip") {
		err = unzip(tmp, part)
	} else {
		if _, err = tmp.Seek(0, io.SeekStart); err == nil {
			err = untar(tmp, part)
		}
	}
	if err != nil {
		os.RemoveAll(part)
		return fmt.Errorf("unpacking: %w", err)
	}
	name := filepath.Base(m.binary())
	if _, err := os.Stat(filepath.Join(part, name)); err != nil {
		os.RemoveAll(part)
		return fmt.Errorf("the download has no %s", name)
	}
	m.mu.Lock()
	running := m.cmd != nil
	m.mu.Unlock()
	if running {
		m.stop() // Windows can't replace files in use
	}
	os.RemoveAll(m.binDir())
	if err := os.Rename(part, m.binDir()); err != nil {
		return err
	}
	// Older builds.
	if ents, err := os.ReadDir(filepath.Join(m.Dir, "bin")); err == nil {
		for _, e := range ents {
			if e.Name() != Build {
				os.RemoveAll(filepath.Join(m.Dir, "bin", e.Name()))
			}
		}
	}
	return nil
}

// fetch downloads url into w, up to limit bytes, counting progress in p.
func (m *Manager) fetch(ctx context.Context, u string, p *Progress, limit int64, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "EdgeTAK")
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	if resp.ContentLength > limit {
		return fmt.Errorf("the file is %s, over the %s limit", humanBytes(resp.ContentLength), humanBytes(limit))
	}
	m.mu.Lock()
	p.Total = resp.ContentLength
	m.mu.Unlock()
	n, err := io.Copy(io.MultiWriter(w, countWriter{m, p}), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return explainWrite(err)
	}
	if n > limit {
		return fmt.Errorf("the file is over the %s limit", humanBytes(limit))
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		return errors.New("the download was cut short; try again")
	}
	return nil
}

func untar(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, ok := wanted(h.Name)
		if !ok {
			continue
		}
		target := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeReg:
			if err := writeFile(target, tr, 0o750); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// Library version links (libllama.so -> libllama.so.1): only
			// to a file in the same folder.
			if strings.ContainsAny(h.Linkname, `/\`) {
				continue
			}
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
		}
	}
}

func unzip(f *os.File, dst string) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return err
	}
	for _, zf := range zr.File {
		name, ok := wanted(zf.Name)
		if !ok || zf.FileInfo().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = writeFile(filepath.Join(dst, name), rc, 0o750)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// wanted picks llama-server and the libraries from an archive (the builds
// also hold a dozen other tools), flattening the top folder.
func wanted(name string) (string, bool) {
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	if base == "." || base == "/" || base == ".." || base == "" {
		return "", false
	}
	switch {
	case base == "llama-server", base == "llama-server.exe", base == "LICENSE":
		return base, true
	case strings.HasSuffix(base, ".dll"), strings.HasSuffix(base, ".dylib"), strings.Contains(base, ".so"):
		return base, true
	}
	return "", false
}

func writeFile(path string, r io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(r, 1<<30)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ---- models ----

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,190}\.gguf$`)

// CheckName validates a model file name.
func CheckName(name string) error {
	if !modelName.MatchString(name) {
		return errors.New("a model file name ends in .gguf and has only letters, digits, dots, dashes, underscores and +")
	}
	return nil
}

// Models lists the model files, by name.
func (m *Manager) Models() []Model {
	out := []Model{}
	ents, _ := os.ReadDir(m.modelsDir())
	for _, e := range ents {
		if e.IsDir() || CheckName(e.Name()) != nil {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, Model{Name: e.Name(), Size: fi.Size(), Modified: fi.ModTime().UTC()})
		}
	}
	slices.SortFunc(out, func(a, b Model) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// HasModel reports whether the model file exists.
func (m *Manager) HasModel(name string) bool {
	if CheckName(name) != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(m.modelsDir(), name))
	return err == nil
}

// ModelSize is the model file's size, or 0.
func (m *Manager) ModelSize(name string) int64 {
	if CheckName(name) != nil {
		return 0
	}
	fi, err := os.Stat(filepath.Join(m.modelsDir(), name))
	if err != nil {
		return 0
	}
	return fi.Size()
}

// RoomFor checks there's space for a file of size bytes and DiskMargin.
func (m *Manager) RoomFor(size int64) error {
	if err := os.MkdirAll(m.modelsDir(), 0o750); err != nil {
		return err
	}
	free, ok := freeBytes(m.modelsDir())
	if ok && size > 0 && uint64(size+DiskMargin) > free {
		return fmt.Errorf("not enough disk space: the model needs %s and %s must stay free, but only %s is free", humanBytes(size), humanBytes(DiskMargin), humanBytes(int64(free)))
	}
	return nil
}

var ggufMagic = []byte("GGUF")

// SaveModel writes a model from r (size bytes, if known), checking that
// it is a GGUF file.
func (m *Manager) SaveModel(name string, r io.Reader, size int64) (Model, error) {
	if err := CheckName(name); err != nil {
		return Model{}, err
	}
	if size > MaxModelSize {
		return Model{}, fmt.Errorf("the file is over the %s limit", humanBytes(MaxModelSize))
	}
	if m.HasModel(name) {
		return Model{}, fmt.Errorf("there is already a model called %s; delete it first", name)
	}
	if err := m.RoomFor(size); err != nil {
		return Model{}, err
	}
	return m.save(name, r, nil)
}

func (m *Manager) save(name string, r io.Reader, p *Progress) (Model, error) {
	tmp, err := os.CreateTemp(m.modelsDir(), ".upload-*.part")
	if err != nil {
		return Model{}, err
	}
	defer os.Remove(tmp.Name())
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil || !bytes.Equal(head, ggufMagic) {
		tmp.Close()
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return Model{}, err
		}
		return Model{}, errors.New("that isn't a GGUF model file (it doesn't start with GGUF)")
	}
	var w io.Writer = tmp
	if p != nil {
		w = io.MultiWriter(tmp, countWriter{m, p})
	}
	n, err := io.Copy(w, io.MultiReader(bytes.NewReader(head), io.LimitReader(r, MaxModelSize)))
	if err == nil && n > MaxModelSize {
		err = fmt.Errorf("the file is over the %s limit", humanBytes(MaxModelSize))
	}
	if err != nil {
		tmp.Close()
		return Model{}, explainWrite(err)
	}
	if err := tmp.Close(); err != nil {
		return Model{}, explainWrite(err)
	}
	dst := filepath.Join(m.modelsDir(), name)
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return Model{}, err
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return Model{}, err
	}
	m.Log.Info("model added", "model", name, "size", fi.Size())
	return Model{Name: name, Size: fi.Size(), Modified: fi.ModTime().UTC()}, nil
}

// NameFromURL is the model file name a link gives.
func NameFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return path.Base(u.Path)
}

// DownloadModel downloads a model from a link in the background.
func (m *Manager) DownloadModel(raw, name string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("the link starts with https:// (or http://)")
	}
	if name == "" {
		name = NameFromURL(raw)
	}
	if err := CheckName(name); err != nil {
		return err
	}
	if m.HasModel(name) {
		return fmt.Errorf("there is already a model called %s; delete it first", name)
	}
	if err := m.RoomFor(0); err != nil {
		return err
	}
	p := &Progress{What: name, URL: u.Redacted()}
	ctx, err := m.begin(p)
	if err != nil {
		return err
	}
	go func() {
		err := m.downloadModel(ctx, raw, name, p)
		if err != nil {
			m.Log.Warn("model download failed", "model", name, "err", err)
		}
		m.finish(err)
	}()
	return nil
}

func (m *Manager) downloadModel(ctx context.Context, raw, name string, p *Progress) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "EdgeTAK")
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return fmt.Errorf("the server answered %s: the model may need you to sign in or accept its license; download it yourself and upload it", resp.Status)
		}
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	if err := m.RoomFor(resp.ContentLength); err != nil {
		return err
	}
	if resp.ContentLength > MaxModelSize {
		return fmt.Errorf("the file is over the %s limit", humanBytes(MaxModelSize))
	}
	m.mu.Lock()
	p.Total = resp.ContentLength
	m.mu.Unlock()
	mod, err := m.save(name, resp.Body, p)
	if err != nil {
		return err
	}
	if resp.ContentLength > 0 && mod.Size != resp.ContentLength {
		os.Remove(filepath.Join(m.modelsDir(), name))
		return errors.New("the download was cut short; try again")
	}
	return nil
}

// DeleteModel removes a model file that isn't in use.
func (m *Manager) DeleteModel(name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	m.mu.Lock()
	inUse := m.want.Model == name
	m.mu.Unlock()
	if inUse {
		return errors.New("the AI provider uses this model; choose another one or turn the local model off first")
	}
	if err := os.Remove(filepath.Join(m.modelsDir(), name)); err != nil {
		if os.IsNotExist(err) {
			return errors.New("no such model")
		}
		return err
	}
	m.Log.Info("model deleted", "model", name)
	return nil
}

// ---- the server process ----

// DefaultThreads leaves EdgeTAK one CPU core, or half of a small machine's.
func DefaultThreads() int {
	n := runtime.NumCPU()
	if n <= 4 {
		return max(1, n/2)
	}
	return n - 1
}

// memAvailable is the memory the system can give a new process
// (MemAvailable on Linux); tests replace it.
var memAvailable = systemMemAvailable

// MemoryNeeded estimates what serving a model takes: the file (mapped into
// memory), its working buffers and the context's key/value cache.
func MemoryNeeded(size int64, context int) int64 {
	if context <= 0 {
		context = 8192
	}
	return size + size/5 + int64(context)*(64<<10) + 256<<20
}

func (m *Manager) markerFile() string { return filepath.Join(m.Dir, "running") }

// Set chooses the model to serve (an empty Model stops it). A changed
// configuration restarts the server and clears an earlier failure.
func (m *Manager) Set(c RunConfig) {
	if c.Threads <= 0 {
		c.Threads = DefaultThreads()
	}
	if c.Context <= 0 {
		c.Context = 8192
	}
	m.mu.Lock()
	changed := c != m.want
	m.want = c
	if changed {
		m.fails, m.gaveUp, m.problem = 0, false, ""
	}
	// EdgeTAK starting: if the model was running when EdgeTAK or the
	// server last stopped (a crash, a power cut, memory running out), don't
	// start it again by itself, in case it was the cause.
	if !m.booted {
		m.booted = true
		if _, err := os.Stat(m.markerFile()); err == nil {
			os.Remove(m.markerFile())
			if c.Model != "" {
				m.gaveUp = true
				m.problem = "EdgeTAK or this server stopped while the local model was running, so it wasn't started again in case the model caused it (for example by using up the memory). Press Try again to start it."
				m.Log.Warn("the local model was running when EdgeTAK last stopped; not starting it again by itself")
			}
		}
	}
	running := m.cmd != nil
	m.mu.Unlock()
	if changed && running {
		m.stop()
	}
	m.kick()
}

// Retry starts again after the server gave up.
func (m *Manager) Retry() {
	m.mu.Lock()
	m.fails, m.gaveUp, m.problem = 0, false, ""
	running := m.cmd != nil
	m.mu.Unlock()
	if running {
		m.stop()
	}
	m.kick()
}

// Endpoint is the running server's address and key; ok is false until the
// model has loaded.
func (m *Manager) Endpoint() (base, key string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || !m.ready {
		return "", "", false
	}
	return fmt.Sprintf("http://127.0.0.1:%d/v1", m.port), m.key, true
}

// NotReady says why Endpoint isn't ready.
func (m *Manager) NotReady() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.problem != "":
		return "the local model isn't running: " + m.problem
	case m.cmd != nil:
		return "the local model is still loading; try again in a moment"
	case m.want.Model == "":
		return "choose a local model on the AI page first"
	default:
		return "the local model is starting; try again in a moment"
	}
}

func (m *Manager) kick() {
	m.mu.Lock()
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	w := m.wake
	m.mu.Unlock()
	select {
	case w <- struct{}{}:
	default:
	}
}

// Run keeps the chosen model served until ctx is done.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	wake := m.wake
	m.mu.Unlock()
	stopLeftover(m.pidFile(), m.binDir())
	for ctx.Err() == nil {
		m.mu.Lock()
		want, gaveUp := m.want, m.gaveUp
		m.mu.Unlock()
		if want.Model == "" || gaveUp || !m.Installed() || !m.HasModel(want.Model) {
			if want.Model != "" && !gaveUp {
				m.mu.Lock()
				if !m.Installed() {
					m.problem = "llama.cpp isn't downloaded yet"
				} else if !m.HasModel(want.Model) {
					m.problem = "the model file " + want.Model + " is missing"
				}
				m.mu.Unlock()
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			continue
		}
		// Never start a model the memory can't hold: the system would
		// swap until EdgeTAK and everything else crawls.
		if avail, ok := memAvailable(); ok {
			if need := MemoryNeeded(m.ModelSize(want.Model), want.Context); uint64(need) > avail {
				m.mu.Lock()
				m.gaveUp = true
				m.problem = fmt.Sprintf("not enough free memory: %s with a %d-token context needs about %s, but only %s is free. Choose a smaller model or context, or free some memory, then press Try again.",
					want.Model, want.Context, humanBytes(need), humanBytes(int64(avail)))
				m.mu.Unlock()
				m.Log.Warn("not starting the local model: not enough free memory", "model", want.Model, "need", need, "available", avail)
				continue
			}
		}
		began := time.Now()
		if err := m.start(want); err != nil {
			m.failed(m.explain(err.Error()))
		} else {
			m.mu.Lock()
			exited := m.exited
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				m.stop()
				return
			case <-exited:
			}
		}
		m.mu.Lock()
		expected := m.stopping || m.want != want
		m.stopping = false
		if !expected {
			m.restarts++
			if time.Since(began) < quickCrash {
				m.fails++
			} else {
				m.fails = 0
			}
			if m.fails >= maxFailures {
				m.gaveUp = true
				m.Log.Error("the local model keeps stopping; not restarting it", "problem", m.problem)
			}
		}
		fails := m.fails
		m.mu.Unlock()
		if !expected {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-time.After(time.Duration(1<<min(fails, 5)) * time.Second):
			}
		}
	}
}

func (m *Manager) failed(problem string) {
	m.mu.Lock()
	m.problem = problem
	m.mu.Unlock()
	m.Log.Warn("local model problem", "problem", problem)
}

func (m *Manager) pidFile() string { return filepath.Join(m.Dir, "llama-server.pid") }

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (m *Manager) start(c RunConfig) error {
	port, err := freePort()
	if err != nil {
		return err
	}
	kb := make([]byte, 24)
	rand.Read(kb)
	key := hex.EncodeToString(kb)
	args := []string{
		"-m", filepath.Join(m.modelsDir(), c.Model),
		"--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"-t", strconv.Itoa(c.Threads), "-c", strconv.Itoa(c.Context),
		"-np", "1", // one answer at a time: the least memory
		"-cram", "0", // no extra prompt cache (8 GB by default)
		"--jinja",            // the model's own chat template, for tool calls
		"--reasoning", "off", // no "thinking": answers come much sooner on a CPU
		"--no-webui", "--offline",
	}
	cmd := exec.Command(m.binary(), args...)
	cmd.Dir = m.binDir()
	// Only what it needs: no LLAMA_ARG_* from EdgeTAK's environment, and
	// the key stays out of the process list.
	env := []string{"LLAMA_API_KEY=" + key, "LLAMA_LOG_COLORS=off"}
	for _, k := range []string{"PATH", "HOME", "TMPDIR", "TEMP", "TMP", "SystemRoot", "LANG"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	cmd.Env = env
	setProcAttr(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	m.mu.Lock()
	m.lines = nil
	m.mu.Unlock()
	if err := cmd.Start(); err != nil {
		return err
	}
	afterStart(cmd.Process)
	os.WriteFile(m.pidFile(), []byte(strconv.Itoa(cmd.Process.Pid)), 0o640)
	os.WriteFile(m.markerFile(), []byte(c.Model), 0o640) // removed when it stops while EdgeTAK runs
	exited := make(chan struct{})
	m.mu.Lock()
	m.cmd, m.exited, m.started, m.running, m.port, m.key, m.ready, m.problem = cmd, exited, time.Now(), c, port, key, false, ""
	m.mu.Unlock()
	m.Log.Info("local model starting", "model", c.Model, "threads", c.Threads, "context", c.Context, "pid", cmd.Process.Pid)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			m.note(sc.Text())
		}
		err := cmd.Wait()
		os.Remove(m.pidFile())
		os.Remove(m.markerFile())
		m.mu.Lock()
		m.cmd, m.ready = nil, false
		expected := m.stopping || m.want != c
		lines := slices.Clone(m.lines)
		m.mu.Unlock()
		if !expected {
			msg := "exited"
			if err != nil {
				msg = err.Error()
			}
			problem := m.explain(msg + "\n" + strings.Join(lines, "\n"))
			m.failed(problem)
			if strings.Contains(problem, "memory") {
				// Out of memory happens again: don't try until asked.
				m.mu.Lock()
				m.gaveUp = true
				m.mu.Unlock()
			}
		}
		close(exited)
	}()
	go m.waitReady(cmd, port, key, exited)
	return nil
}

// waitReady polls the health endpoint until the model has loaded.
func (m *Manager) waitReady(cmd *exec.Cmd, port int, key string, exited chan struct{}) {
	hc := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(readyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			return
		case <-time.After(time.Second):
		}
		req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/health", port), nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := hc.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			m.mu.Lock()
			if m.cmd == cmd {
				m.ready = true
			}
			m.mu.Unlock()
			m.Log.Info("local model ready", "after", time.Since(deadline.Add(-readyTimeout)).Round(time.Second))
			return
		}
	}
}

func (m *Manager) note(line string) {
	line = strings.TrimRight(line, "\r")
	if line == "" {
		return
	}
	m.mu.Lock()
	m.lines = append(m.lines, line)
	if len(m.lines) > logLines {
		m.lines = m.lines[len(m.lines)-logLines:]
	}
	m.mu.Unlock()
	// llama.cpp measured the free memory and found the model doesn't fit,
	// but carries on loading anyway; stop it before the system swaps.
	if strings.Contains(line, "unable to fit model into system memory") {
		m.mu.Lock()
		m.gaveUp = true
		m.problem = "not enough free memory: llama.cpp found that the model doesn't fit in this server's free memory, so EdgeTAK stopped it. Choose a smaller model or context, or free some memory, then press Try again."
		m.mu.Unlock()
		m.Log.Warn("stopping the local model: llama.cpp says it doesn't fit in memory")
		go m.stop()
	}
}

func (m *Manager) stop() {
	m.mu.Lock()
	cmd, exited := m.cmd, m.exited
	if cmd != nil {
		m.stopping = true
	}
	m.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	interrupt(cmd.Process)
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		cmd.Process.Kill()
		<-exited
	}
}

// Stop ends the server (EdgeTAK shutting down).
func (m *Manager) Stop() { m.stop() }

// Status reports everything the AI page shows.
func (m *Manager) Status() Status {
	ok, why := Supported()
	st := Status{Supported: ok, Unsupported: why, Platform: Platform(), Build: Build, Installed: m.Installed(),
		Models: m.Models(), CPUs: runtime.NumCPU()}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dl != nil {
		p := *m.dl
		st.Download = &p
	}
	st.DownloadErr = m.dlErr
	st.Running = m.cmd != nil
	st.Ready = st.Running && m.ready
	if st.Running {
		st.Model, st.Started = m.running.Model, m.started
	}
	st.Problem, st.GaveUp, st.Restarts = m.problem, m.gaveUp, m.restarts
	st.Log = slices.Clone(m.lines)
	if st.Log == nil {
		st.Log = []string{}
	}
	return st
}

// ---- plain-language problems ----

var missingLib = regexp.MustCompile(`error while loading shared libraries: ([^:]+):`)

var debPackage = map[string]string{
	"libgomp.so.1":   "libgomp1",
	"libssl.so.3":    "libssl3",
	"libcrypto.so.3": "libssl3",
	"libstdc++.so.6": "libstdc++6",
	"libgcc_s.so.1":  "libgcc-s1",
	"libvulkan.so.1": "libvulkan1",
	"libcurl.so.4":   "libcurl4",
}

// rpmPackage is the same for RHEL, Rocky, AlmaLinux and Fedora.
var rpmPackage = map[string]string{
	"libgomp.so.1":   "libgomp",
	"libssl.so.3":    "openssl-libs",
	"libcrypto.so.3": "openssl-libs",
	"libstdc++.so.6": "libstdc++",
	"libgcc_s.so.1":  "libgcc",
	"libvulkan.so.1": "vulkan-loader",
	"libcurl.so.4":   "libcurl",
}

// explain turns llama-server's output into what to do about it.
func (m *Manager) explain(out string) string {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(out, "GLIBC_") && strings.Contains(out, "not found"),
		strings.Contains(out, "GLIBCXX_") && strings.Contains(out, "not found"),
		strings.Contains(out, "CXXABI_") && strings.Contains(out, "not found"):
		newer := "Debian 13, Raspberry Pi OS 13 (Trixie), Ubuntu 24.04 or newer"
		if runtime.GOARCH == "amd64" {
			newer = "Debian 12, Ubuntu 22.04 or newer"
		}
		return "this system is too old for llama.cpp's ready-made build (it needs " + newer + "). Run Ollama or llama.cpp on another computer and choose the OpenAI-style provider instead."
	case missingLib.MatchString(out):
		lib := missingLib.FindStringSubmatch(out)[1]
		if pkg, ok := debPackage[lib]; ok {
			return fmt.Sprintf("llama.cpp needs the %s library, which isn't installed. Install it (on Debian or Raspberry Pi OS: sudo apt install %s; on RHEL, Rocky or AlmaLinux: sudo dnf install %s), then press Try again.", lib, pkg, rpmPackage[lib])
		}
		return fmt.Sprintf("llama.cpp needs the %s library, which isn't installed. Install it, then press Try again.", lib)
	case strings.Contains(low, "illegal instruction"):
		return "this CPU is too old for llama.cpp's ready-made build."
	case strings.Contains(low, "bad system call"):
		return "the EdgeTAK service's sandbox stopped llama.cpp (a blocked system call). Please report this."
	case strings.Contains(out, "signal: killed"):
		return "the system ran out of memory and stopped the model. Choose a smaller model or a smaller context, or add memory."
	case strings.Contains(low, "failed to allocate"), strings.Contains(low, "out of memory"), strings.Contains(low, "cannot allocate memory"), strings.Contains(low, "bad_alloc"):
		return "there isn't enough memory for this model. Choose a smaller model (or a smaller context)."
	case strings.Contains(low, "unknown model architecture"):
		return "this llama.cpp doesn't know the model's kind (architecture). Try another model."
	case strings.Contains(low, "failed to load model"), strings.Contains(low, "error loading model"), strings.Contains(low, "invalid magic"), strings.Contains(low, "failed to read"):
		return "llama.cpp couldn't load the model: the file may be damaged or incomplete, or a kind it doesn't support. Try another model."
	case runtime.GOOS == "linux" && strings.Contains(low, "no such file or directory") && strings.Contains(low, "fork/exec"):
		return "llama.cpp can't run on this system (no GNU C library). Run Ollama or llama.cpp on another computer and choose the OpenAI-style provider instead."
	case strings.Contains(low, "permission denied"):
		return "llama.cpp isn't allowed to run from EdgeTAK's data folder (" + m.binDir() + ")."
	}
	// The last meaningful line.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return "llama.cpp stopped: " + l
		}
	}
	return "llama.cpp stopped."
}

func explainWrite(err error) error {
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "no space left") || strings.Contains(s, "not enough space") || strings.Contains(s, "disk is full") {
		return errors.New("the disk is full")
	}
	return err
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%d KB", n>>10)
	}
}
