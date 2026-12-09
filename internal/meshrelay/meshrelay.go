// Package meshrelay runs MeshRelay Server (github.com/RyanR3/MeshRelayServer,
// AGPL-3.0), a push-to-talk voice relay for the MeshRelay phone app, next
// to EdgeTAK. It downloads a pinned release (checked against its SHA-256)
// and supervises one MeshRelay process in its "managed" mode: its dashboard
// listens on 127.0.0.1 only, behind EdgeTAK's HTTPS proxy; its own updater is
// off (EdgeTAK installs updates); and EdgeTAK links it to itself as a TAK
// client through MeshRelay's provisioning API, with a random bearer token.
package meshrelay

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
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

// Version is the MeshRelay release EdgeTAK downloads, tested with it.
const Version = "v4.17.0"

// DownloadBase is where MeshRelay publishes its releases (tests replace it).
var DownloadBase = "https://github.com/RyanR3/MeshRelayServer/releases/download/"

type asset struct{ name, sha256 string }

// The server builds of Version, with the SHA-256 its SHA256SUMS lists.
var assets = map[string]asset{
	"linux/amd64": {"ptt-server-linux", "ad44471eb8f658aedd80c642305ce5847502383a93d1a29a93490052cbcefdb2"},
	"linux/arm64": {"ptt-server-linux-arm64", "79f51fb033c5ff078ea6e4b8a2631dde4cddab51cbfb418d718e8fb90fde2c16"},
}

// webAsset is the dashboard's files (the same for every platform).
var webAsset = asset{"web.tar.gz", "07a077a911ae53a6cae690589c44debacf43c62a8bfa43605eeb72fce8ab9167"}

const (
	logLines    = 80
	maxFailures = 5               // quick crashes in a row before giving up
	quickCrash  = 1 * time.Minute // a run shorter than this counts as a failure
	binName     = "meshrelay"
	// ManagedName is what MeshRelay's dashboard says manages it.
	ManagedName = "EdgeTAK"
)

// RunConfig is how MeshRelay runs; Enabled false stops it.
type RunConfig struct {
	Enabled bool
	PTTPort int    // UDP port for the phones
	Token   string // bearer token for MeshRelay's provisioning API
}

// Progress is a running download.
type Progress struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

// Status is what the console's MeshRelay page shows.
type Status struct {
	Supported   bool      `json:"supported"`
	Unsupported string    `json:"unsupported,omitempty"`
	Platform    string    `json:"platform"`
	Latest      string    `json:"latest"`    // the version this EdgeTAK installs
	Installed   string    `json:"installed"` // the version downloaded ("" = none)
	Download    *Progress `json:"download,omitempty"`
	DownloadErr string    `json:"download_error,omitempty"`
	Running     bool      `json:"running"`
	Ready       bool      `json:"ready"`
	Started     time.Time `json:"started,omitzero"`
	Problem     string    `json:"problem,omitempty"`
	GaveUp      bool      `json:"gave_up,omitempty"`
	Restarts    int       `json:"restarts"`
	Log         []string  `json:"log"`
}

// Manager keeps MeshRelay's program in BinDir, its data (accounts, agencies,
// its TAK link) in DataDir and its radio recordings in RecordingDir.
type Manager struct {
	BinDir       string // <data>/meshrelay-bin: downloaded, never backed up
	DataDir      string // <data>/meshrelay: MeshRelay's working folder
	RecordingDir string // <data>/meshrelay-recordings
	Log          *slog.Logger
	HTTP         *http.Client // downloads; nil = a default client

	mu       sync.Mutex
	want     RunConfig
	cmd      *exec.Cmd
	exited   chan struct{}
	started  time.Time
	running  RunConfig
	port     int
	ready    bool
	lines    []string
	problem  string
	fails    int
	gaveUp   bool
	restarts int
	wake     chan struct{}
	stopping bool
	paused   bool // its folder is being replaced

	dl       *Progress
	dlErr    string
	dlCancel context.CancelFunc
}

// Platform is this system as Go names it.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// Supported reports whether MeshRelay's builds run here, and why not.
func Supported() (bool, string) {
	if runtime.GOOS != "linux" {
		return false, "MeshRelay runs on Linux only; on this system, run MeshRelay on a Linux computer and link it to EdgeTAK in its own dashboard (Settings → TAK Server)"
	}
	if _, ok := assets[Platform()]; !ok {
		return false, fmt.Sprintf("MeshRelay has no build for %s (only 64-bit Intel/AMD and ARM)", Platform())
	}
	return true, ""
}

var versionRE = regexp.MustCompile(`^v[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,6}$`)

// Installed is the downloaded version, or "".
func (m *Manager) Installed() string {
	b, err := os.ReadFile(filepath.Join(m.BinDir, "current"))
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(b))
	if !versionRE.MatchString(v) {
		return ""
	}
	if _, err := os.Stat(filepath.Join(m.BinDir, v, binName)); err != nil {
		return ""
	}
	return v
}

func (m *Manager) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

// ---- download ----

// Install downloads Version in the background; a running MeshRelay is
// restarted on the new version once it is in place.
func (m *Manager) Install() error {
	if ok, why := Supported(); !ok {
		return errors.New(why)
	}
	a := assets[Platform()]
	m.mu.Lock()
	if m.dl != nil {
		m.mu.Unlock()
		return errors.New("MeshRelay is downloading already")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Progress{}
	m.dl, m.dlErr, m.dlCancel = p, "", cancel
	m.mu.Unlock()
	go func() {
		err := m.install(ctx, a, p)
		m.mu.Lock()
		if err != nil && !errors.Is(err, context.Canceled) {
			m.dlErr = err.Error()
		}
		m.dl, m.dlCancel = nil, nil
		if err == nil {
			m.problem, m.fails, m.gaveUp = "", 0, false
		}
		running := m.cmd != nil
		m.mu.Unlock()
		cancel()
		if err != nil {
			m.Log.Warn("MeshRelay download failed", "err", err)
			return
		}
		m.Log.Info("MeshRelay downloaded", "version", Version)
		if running {
			m.stop() // restart on the new version
		}
		m.kick()
	}()
	return nil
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

func (m *Manager) install(ctx context.Context, a asset, p *Progress) error {
	if err := os.MkdirAll(m.BinDir, 0o750); err != nil {
		return err
	}
	part := filepath.Join(m.BinDir, Version+".part")
	os.RemoveAll(part)
	if err := os.MkdirAll(filepath.Join(part, "web"), 0o750); err != nil {
		return err
	}
	defer os.RemoveAll(part)
	bin, err := m.fetch(ctx, a, p, 200<<20)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(part, binName), bin, 0o750); err != nil {
		return err
	}
	web, err := m.fetch(ctx, webAsset, p, 50<<20)
	if err != nil {
		return err
	}
	if err := untarWeb(bytes.NewReader(web), filepath.Join(part, "web")); err != nil {
		return fmt.Errorf("unpacking the dashboard files: %w", err)
	}
	if _, err := os.Stat(filepath.Join(part, "web", "index.html")); err != nil {
		return errors.New("the dashboard download has no index.html")
	}
	dst := filepath.Join(m.BinDir, Version)
	old := m.Installed()
	if old == Version {
		// Reinstalling the running version: stop it while its folder is
		// replaced (Install's caller starts it again).
		m.mu.Lock()
		m.paused = true
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			m.paused = false
			m.mu.Unlock()
		}()
		m.stop()
	}
	os.RemoveAll(dst)
	if err := os.Rename(part, dst); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(m.BinDir, "current"), []byte(Version+"\n"), 0o640); err != nil {
		return err
	}
	// Other versions: the running one stays until it restarts.
	if ents, err := os.ReadDir(m.BinDir); err == nil {
		for _, e := range ents {
			if e.IsDir() && versionRE.MatchString(e.Name()) && e.Name() != Version && e.Name() != old {
				os.RemoveAll(filepath.Join(m.BinDir, e.Name()))
			}
		}
	}
	return nil
}

// fetch downloads one release file, up to limit bytes, and checks its SHA-256.
func (m *Manager) fetch(ctx context.Context, a asset, p *Progress, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, DownloadBase+Version+"/"+a.name, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "EdgeTAK")
	resp, err := m.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: the server answered %s", a.name, resp.Status)
	}
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("%s is larger than expected", a.name)
	}
	if resp.ContentLength > 0 {
		m.mu.Lock()
		p.Total += resp.ContentLength
		m.mu.Unlock()
	}
	var buf bytes.Buffer
	n, err := io.Copy(io.MultiWriter(&buf, countWriter{m, p}), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, fmt.Errorf("%s is larger than expected", a.name)
	}
	sum := sha256.Sum256(buf.Bytes())
	if got := hex.EncodeToString(sum[:]); got != a.sha256 {
		return nil, fmt.Errorf("%s doesn't match MeshRelay's published checksum (got %s…); try again", a.name, got[:12])
	}
	return buf.Bytes(), nil
}

// untarWeb unpacks web.tar.gz's web/ folder into dst.
func untarWeb(r io.Reader, dst string) error {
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
		name := path.Clean(strings.ReplaceAll(h.Name, `\`, "/"))
		rel, ok := strings.CutPrefix(name, "web/")
		if !ok || rel == "" || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") || path.IsAbs(rel) {
			continue
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(tr, 64<<20))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		}
	}
}

// ---- the process ----

// Set chooses how MeshRelay runs. A changed configuration restarts it and
// clears an earlier failure.
func (m *Manager) Set(c RunConfig) {
	m.mu.Lock()
	changed := c != m.want
	m.want = c
	if changed {
		m.fails, m.gaveUp, m.problem = 0, false, ""
	}
	running := m.cmd != nil
	m.mu.Unlock()
	if changed && running {
		m.stop()
	}
	m.kick()
}

// Restart stops MeshRelay and starts it again (also after it gave up).
func (m *Manager) Restart() {
	m.mu.Lock()
	m.fails, m.gaveUp, m.problem = 0, false, ""
	running := m.cmd != nil
	m.mu.Unlock()
	if running {
		m.stop()
	}
	m.kick()
}

// Base is the running MeshRelay's dashboard address on loopback; ok is false
// until it answers.
func (m *Manager) Base() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || !m.ready {
		return "", false
	}
	return fmt.Sprintf("http://127.0.0.1:%d", m.port), true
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

// Run keeps MeshRelay running while it is wanted, until ctx is done.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	wake := m.wake
	m.mu.Unlock()
	stopLeftover(m.pidFile(), m.BinDir)
	for ctx.Err() == nil {
		m.mu.Lock()
		want, gaveUp, paused := m.want, m.gaveUp, m.paused
		m.mu.Unlock()
		ver := m.Installed()
		if !want.Enabled || gaveUp || paused || ver == "" {
			if want.Enabled && ver == "" {
				m.mu.Lock()
				m.problem = "MeshRelay isn't downloaded yet"
				m.mu.Unlock()
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			continue
		}
		began := time.Now()
		if err := m.start(want, ver); err != nil {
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
				m.Log.Error("MeshRelay keeps stopping; not restarting it", "problem", m.problem)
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
	m.Log.Warn("MeshRelay problem", "problem", problem)
}

func (m *Manager) pidFile() string { return filepath.Join(m.DataDir, "meshrelay.pid") }

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (m *Manager) start(c RunConfig, ver string) error {
	if err := os.MkdirAll(m.DataDir, 0o750); err != nil {
		return err
	}
	// Recordings hold every transmission in the clear: owner only.
	if err := os.MkdirAll(m.RecordingDir, 0o700); err != nil {
		return err
	}
	os.Chmod(m.RecordingDir, 0o700)
	port, err := freePort()
	if err != nil {
		return err
	}
	dir := filepath.Join(m.BinDir, ver)
	cmd := exec.Command(filepath.Join(dir, binName), "-config", "config.json")
	cmd.Dir = m.DataDir
	// Everything from the environment, which overrides its config.json:
	// nothing of EdgeTAK's own environment but the basics.
	env := []string{
		"MESHRELAY_MANAGED=" + ManagedName,
		"MESHRELAY_MANAGE_TOKEN=" + c.Token,
		"MESHRELAY_WEB_BIND=127.0.0.1",
		"MESHRELAY_WEB_PORT=" + strconv.Itoa(port),
		"MESHRELAY_PTT_PORT=" + strconv.Itoa(c.PTTPort),
		"MESHRELAY_WEB_DIR=" + filepath.Join(dir, "web"),
		"MESHRELAY_RECORDING_DIR=" + m.RecordingDir,
		// Speech-to-text models: kept across MeshRelay versions, not backed up.
		"MESHRELAY_TRANSCRIBE_DIR=" + filepath.Join(m.BinDir, "transcribe"),
		// EdgeTAK's HTTPS proxy, on this machine, says who the browser is.
		"MESHRELAY_TRUST_PROXY=1",
		"MESHRELAY_TRUSTED_PROXIES=127.0.0.1/32,::1/128",
	}
	for _, k := range []string{"PATH", "HOME", "TMPDIR", "LANG", "TZ"} {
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
	os.WriteFile(m.pidFile(), []byte(strconv.Itoa(cmd.Process.Pid)), 0o640)
	exited := make(chan struct{})
	m.mu.Lock()
	m.cmd, m.exited, m.started, m.running, m.port, m.ready, m.problem = cmd, exited, time.Now(), c, port, false, ""
	m.mu.Unlock()
	m.Log.Info("MeshRelay starting", "version", ver, "ptt_port", c.PTTPort, "pid", cmd.Process.Pid)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			m.note(sc.Text())
		}
		err := cmd.Wait()
		os.Remove(m.pidFile())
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
			m.failed(m.explain(msg + "\n" + strings.Join(lines, "\n")))
		}
		close(exited)
	}()
	go m.waitReady(cmd, port, exited)
	return nil
}

// waitReady polls MeshRelay's health check until it answers.
func (m *Manager) waitReady(cmd *exec.Cmd, port int, exited chan struct{}) {
	hc := &http.Client{Timeout: 3 * time.Second}
	for i := 0; i < 120; i++ {
		select {
		case <-exited:
			return
		case <-time.After(500 * time.Millisecond):
		}
		resp, err := hc.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port))
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode < 500 {
			m.mu.Lock()
			if m.cmd == cmd {
				m.ready = true
			}
			m.mu.Unlock()
			m.Log.Info("MeshRelay ready")
			return
		}
	}
}

// password lines MeshRelay may log are kept out of the console.
var secretLine = regexp.MustCompile(`(?i)(password|token|secret)\s*[:=]\s*\S+`)

func (m *Manager) note(line string) {
	line = strings.TrimRight(line, "\r")
	if line == "" {
		return
	}
	line = secretLine.ReplaceAllString(line, "$1: …")
	m.mu.Lock()
	m.lines = append(m.lines, line)
	if len(m.lines) > logLines {
		m.lines = m.lines[len(m.lines)-logLines:]
	}
	m.mu.Unlock()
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

// Stop ends MeshRelay (EdgeTAK shutting down).
func (m *Manager) Stop() { m.stop() }

// Remove stops MeshRelay and deletes its program, its speech-to-text models
// and its data (dashboard accounts, agencies, its TAK link); with
// recordings, its radio recordings too.
func (m *Manager) Remove(recordings bool) error {
	m.CancelDownload()
	for i := 0; i < 300; i++ {
		m.mu.Lock()
		busy := m.dl != nil
		m.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	m.Set(RunConfig{})
	m.stop()
	m.mu.Lock()
	m.lines, m.problem, m.dlErr, m.restarts, m.fails, m.gaveUp = nil, "", "", 0, 0, false
	m.mu.Unlock()
	var errs []error
	if ents, err := os.ReadDir(m.BinDir); err == nil {
		for _, e := range ents {
			if e.Name() == "request" {
				continue // the firewall helper's request, still to be read
			}
			errs = append(errs, os.RemoveAll(filepath.Join(m.BinDir, e.Name())))
		}
	}
	errs = append(errs, os.RemoveAll(m.DataDir))
	if recordings {
		errs = append(errs, os.RemoveAll(m.RecordingDir))
	}
	return errors.Join(errs...)
}

// Recordings is how many radio recordings MeshRelay has kept.
func (m *Manager) Recordings() int {
	n := 0
	filepath.WalkDir(m.RecordingDir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			n++
		}
		return nil
	})
	return n
}

// Status reports what the console shows.
func (m *Manager) Status() Status {
	ok, why := Supported()
	st := Status{Supported: ok, Unsupported: why, Platform: Platform(), Latest: Version, Installed: m.Installed()}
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
		st.Started = m.started
	}
	st.Problem, st.GaveUp, st.Restarts = m.problem, m.gaveUp, m.restarts
	st.Log = slices.Clone(m.lines)
	if st.Log == nil {
		st.Log = []string{}
	}
	return st
}

// InitialPassword is the first dashboard password MeshRelay made, until
// the admin has changed it (MeshRelay then deletes the file).
func (m *Manager) InitialPassword() string {
	b, err := os.ReadFile(filepath.Join(m.DataDir, "initial_admin_password.txt"))
	if err != nil {
		return ""
	}
	// The user name ("admin") on one line, then the password.
	lines := strings.Fields(string(b))
	if len(lines) == 0 {
		return ""
	}
	pw := lines[len(lines)-1]
	if len(pw) > 200 {
		return ""
	}
	return pw
}

// explain turns MeshRelay's output into what to do about it.
func (m *Manager) explain(out string) string {
	low := strings.ToLower(out)
	switch {
	case strings.Contains(low, "address already in use"):
		return "MeshRelay's phone port is in use by another program; choose another port."
	case strings.Contains(low, "bad system call"), strings.Contains(low, "signal: bad system call"):
		return "the EdgeTAK service's sandbox stopped MeshRelay (a blocked system call). Update EdgeTAK or rerun its installer, which allows it."
	case strings.Contains(low, "permission denied"):
		return "MeshRelay isn't allowed to run from EdgeTAK's data folder (" + m.BinDir + ")."
	case strings.Contains(low, "exec format error"):
		return "the MeshRelay download doesn't match this system; download it again."
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return "MeshRelay stopped: " + l
		}
	}
	return "MeshRelay stopped."
}

// ---- MeshRelay's provisioning API ----

// LinkRequest is what MeshRelay's /api/managed/tak needs to enroll with
// EdgeTAK and connect to it as a TAK client.
type LinkRequest struct {
	AgencyID   string   `json:"agency_id"`
	Host       string   `json:"host"`
	StreamPort int      `json:"stream_port"`
	EnrollPort int      `json:"enroll_port"`
	APIPort    int      `json:"api_port"`
	Username   string   `json:"username"`
	Password   string   `json:"password"`
	Callsign   string   `json:"callsign,omitempty"`
	TrustPEMs  []string `json:"trust_pems"`
	Force      bool     `json:"force,omitempty"`
}

// ErrLinkedByHand is MeshRelay refusing to replace a TAK connection an
// operator set up in its own dashboard.
var ErrLinkedByHand = errors.New("MeshRelay already has a TAK connection that was set up in its own dashboard")

// Link asks MeshRelay to enroll with EdgeTAK and connect.
func (m *Manager) Link(ctx context.Context, req LinkRequest) (map[string]any, error) {
	body, _ := json.Marshal(req)
	return m.managed(ctx, http.MethodPost, "/api/managed/tak", body)
}

// LinkStatus is MeshRelay's TAK connection for agency.
func (m *Manager) LinkStatus(ctx context.Context, agency string) (map[string]any, error) {
	return m.managed(ctx, http.MethodGet, "/api/managed/tak?agency_id="+agency, nil)
}

func (m *Manager) managed(ctx context.Context, method, p string, body []byte) (map[string]any, error) {
	base, ok := m.Base()
	if !ok {
		return nil, errors.New("MeshRelay isn't running")
	}
	m.mu.Lock()
	token := m.running.Token
	m.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, method, base+p, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	json.Unmarshal(b, &out)
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusConflict {
			return out, ErrLinkedByHand
		}
		msg, _ := out["error"].(string)
		if msg == "" {
			msg = resp.Status
		}
		return out, errors.New(msg)
	}
	return out, nil
}
