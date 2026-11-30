package llamacpp

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain doubles as a fake llama-server when the manager starts this
// test binary (it gets llama-server's flags instead of test flags).
func TestMain(m *testing.M) {
	if slices.Contains(os.Args, "--jinja") {
		fakeServer(os.Args[1:])
		return
	}
	os.Exit(m.Run())
}

func fakeServer(args []string) {
	arg := func(name string) string {
		for i, a := range args {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	model := arg("-m")
	if strings.Contains(model, "crash") {
		fmt.Println("llama-server: error while loading shared libraries: libgomp.so.1: cannot open shared object file: No such file or directory")
		os.Exit(127)
	}
	if strings.Contains(model, "nofit") {
		// What llama.cpp prints when the model is too big, before loading it anyway.
		fmt.Println("common_fit_params: failed to fit params to free device memory: was unable to fit model into system memory by reducing context, abort")
	}
	key := os.Getenv("LLAMA_API_KEY")
	if key == "" || os.Getenv("LLAMA_ARG_CTX_SIZE") != "" {
		fmt.Println("environment not cleaned")
		os.Exit(3)
	}
	start := time.Now()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if time.Since(start) < 500*time.Millisecond {
			w.WriteHeader(http.StatusServiceUnavailable) // loading
			return
		}
		io.WriteString(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":"ready %s %s"}}]}`, arg("-c"), filepath.Base(model))
	})
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt)
		<-ch
		os.Exit(0)
	}()
	fmt.Println("main: server is listening on http://127.0.0.1:" + arg("--port"))
	http.ListenAndServe("127.0.0.1:"+arg("--port"), mux)
}

func testManager(t *testing.T) *Manager {
	t.Helper()
	return &Manager{Dir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// fakeArchive is a llama.cpp build holding this test binary as
// llama-server, a library and a tool that shouldn't be unpacked.
func fakeArchive(t *testing.T) []byte {
	t.Helper()
	exe, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"llama-b1/llama-server": exe, "llama-b1/libllama.so.1": []byte("lib"), "llama-b1/llama-bench": []byte("tool")}
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&buf)
		for name, b := range map[string][]byte{"llama-server.exe": exe, "llama.dll": []byte("lib"), "llama-bench.exe": []byte("tool")} {
			f, _ := zw.Create(name)
			f.Write(b)
		}
		zw.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, b := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write(b)
	}
	tw.WriteHeader(&tar.Header{Name: "llama-b1/libllama.so", Typeflag: tar.TypeSymlink, Linkname: "libllama.so.1"})
	tw.WriteHeader(&tar.Header{Name: "llama-b1/evil", Typeflag: tar.TypeSymlink, Linkname: "../../etc/passwd"})
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func install(t *testing.T, m *Manager) {
	t.Helper()
	arc := fakeArchive(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(arc) }))
	t.Cleanup(srv.Close)
	oldBase, oldAsset := DownloadBase, assets[Platform()]
	t.Cleanup(func() { DownloadBase = oldBase; assets[Platform()] = oldAsset })
	DownloadBase = srv.URL + "/"
	sum := sha256.Sum256(arc)
	assets[Platform()] = asset{oldAsset.name, hex.EncodeToString(sum[:])}
	if err := m.Install(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "llama.cpp downloaded", func() bool { return m.Status().Download == nil })
	if st := m.Status(); st.DownloadErr != "" || !st.Installed {
		t.Fatalf("install: %+v", st)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 1800; i++ { // 90 s: antivirus can scan each new process for a while
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestInstall(t *testing.T) {
	if _, ok := assets[Platform()]; !ok {
		t.Skip("no build for this platform")
	}
	m := testManager(t)
	install(t, m)
	ents, _ := os.ReadDir(m.binDir())
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	for _, n := range names {
		if strings.Contains(n, "bench") || n == "evil" {
			t.Fatalf("unpacked %s: %v", n, names)
		}
	}
	if runtime.GOOS != "windows" && !slices.Contains(names, "libllama.so") {
		t.Fatalf("library link missing: %v", names)
	}

	// A download that doesn't match the checksum is refused.
	m2 := testManager(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("tampered")) }))
	defer srv.Close()
	old := DownloadBase
	defer func() { DownloadBase = old }()
	DownloadBase = srv.URL + "/"
	if err := m2.Install(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failed download", func() bool { return m2.Status().Download == nil })
	if st := m2.Status(); st.Installed || !strings.Contains(st.DownloadErr, "checksum") {
		t.Fatalf("tampered download: %+v", st)
	}
}

func gguf(n int) []byte { return append([]byte("GGUF"), bytes.Repeat([]byte{1}, n)...) }

func TestModels(t *testing.T) {
	m := testManager(t)
	if _, err := m.SaveModel("../x.gguf", bytes.NewReader(gguf(10)), 14); err == nil {
		t.Fatal("path in the name accepted")
	}
	if _, err := m.SaveModel("notes.gguf", strings.NewReader("hello world"), 11); err == nil || !strings.Contains(err.Error(), "GGUF") {
		t.Fatalf("non-GGUF: %v", err)
	}
	if _, err := m.SaveModel("tiny.gguf", bytes.NewReader(gguf(100)), 104); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveModel("tiny.gguf", bytes.NewReader(gguf(100)), 104); err == nil {
		t.Fatal("duplicate accepted")
	}
	if ms := m.Models(); len(ms) != 1 || ms[0].Name != "tiny.gguf" || ms[0].Size != 104 {
		t.Fatalf("models = %+v", ms)
	}
	if err := m.RoomFor(1 << 60); err == nil {
		t.Fatal("an impossible size fits")
	}

	// From a link, with the name taken from it.
	body := gguf(5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "gated") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	if err := m.DownloadModel("ftp://x/y.gguf", ""); err == nil {
		t.Fatal("ftp accepted")
	}
	if err := m.DownloadModel(srv.URL+"/org/repo/resolve/main/small-q4_k_m.gguf?download=true", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "model download", func() bool { return m.Status().Download == nil })
	if !m.HasModel("small-q4_k_m.gguf") || m.ModelSize("small-q4_k_m.gguf") != int64(len(body)) {
		t.Fatalf("downloaded model: %+v %s", m.Models(), m.Status().DownloadErr)
	}
	m.DownloadModel(srv.URL+"/gated/x.gguf", "")
	waitFor(t, "gated download", func() bool { return m.Status().Download == nil })
	if e := m.Status().DownloadErr; !strings.Contains(e, "license") {
		t.Fatalf("gated: %q", e)
	}
	if m.HasModel("x.gguf") {
		t.Fatal("a failed download left a model")
	}

	m.Set(RunConfig{Model: "tiny.gguf"})
	if err := m.DeleteModel("tiny.gguf"); err == nil {
		t.Fatal("deleted the model in use")
	}
	m.Set(RunConfig{})
	if err := m.DeleteModel("tiny.gguf"); err != nil {
		t.Fatal(err)
	}
}

func TestRun(t *testing.T) {
	if _, ok := assets[Platform()]; !ok {
		t.Skip("no build for this platform")
	}
	m := testManager(t)
	install(t, m)
	for _, n := range []string{"a.gguf", "b.gguf", "crash.gguf"} {
		if _, err := m.SaveModel(n, bytes.NewReader(gguf(10)), 14); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	ask := func(withKey bool) (int, string) {
		t.Helper()
		base, key, ok := m.Endpoint()
		if !ok {
			t.Fatal("not ready")
		}
		req, _ := http.NewRequest("POST", base+"/chat/completions", strings.NewReader("{}"))
		if withKey {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	ready := func() bool { _, _, ok := m.Endpoint(); return ok }

	if _, _, ok := m.Endpoint(); ok || !strings.Contains(m.NotReady(), "choose") {
		t.Fatalf("ready with no model: %s", m.NotReady())
	}
	m.Set(RunConfig{Model: "a.gguf", Context: 4096})
	waitFor(t, "model a ready", ready)
	if code, body := ask(true); code != 200 || !strings.Contains(body, "ready 4096 a.gguf") {
		t.Fatalf("answer = %d %s", code, body)
	}
	if code, _ := ask(false); code != 401 {
		t.Fatalf("no key = %d", code)
	}
	if st := m.Status(); !st.Ready || st.Model != "a.gguf" || st.Restarts != 0 {
		t.Fatalf("status = %+v", st)
	}

	// Another model restarts it (not counted as a crash).
	m.Set(RunConfig{Model: "b.gguf", Context: 8192})
	waitFor(t, "model b ready", func() bool { return ready() && m.Status().Model == "b.gguf" })
	if _, body := ask(true); !strings.Contains(body, "ready 8192 b.gguf") {
		t.Fatalf("after switching: %s", body)
	}
	if st := m.Status(); st.Restarts != 0 || st.Problem != "" {
		t.Fatalf("switch counted as a crash: %+v", st)
	}

	// A server that can't start: retried, then given up, in plain words.
	m.Set(RunConfig{Model: "crash.gguf"})
	for i := 0; i < 1800 && !m.Status().GaveUp; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	st := m.Status()
	if !st.GaveUp || !strings.Contains(st.Problem, "sudo apt install libgomp1") || st.Restarts != maxFailures {
		t.Fatalf("crash: %+v", st)
	}
	if !strings.Contains(m.NotReady(), "libgomp1") {
		t.Fatalf("not ready: %s", m.NotReady())
	}

	// Choosing a good model again clears it.
	m.Set(RunConfig{Model: "a.gguf"})
	waitFor(t, "recovered", ready)
	m.Set(RunConfig{})
	waitFor(t, "stopped", func() bool { return !m.Status().Running })
}

func TestExplain(t *testing.T) {
	m := testManager(t)
	for out, want := range map[string]string{
		"./llama-server: /lib/aarch64-linux-gnu/libc.so.6: version `GLIBC_2.38' not found": "too old",
		"/lib/x86_64-linux-gnu/libstdc++.so.6: version `GLIBCXX_3.4.32' not found":         "too old",
		"error while loading shared libraries: libssl.so.3: cannot open shared object":     "apt install libssl3",
		"signal: killed": "ran out of memory",
		"llama_model_load: error loading model: unknown model architecture: 'foo'": "architecture",
		"gguf_init_from_file: invalid magic characters":                            "damaged",
		"exit status 1\nsomething odd happened":                                    "something odd happened",
	} {
		if got := m.explain(out); !strings.Contains(got, want) {
			t.Errorf("explain(%q) = %q, want %q", out, got, want)
		}
	}
}

func TestProtection(t *testing.T) {
	if _, ok := assets[Platform()]; !ok {
		t.Skip("no build for this platform")
	}
	m := testManager(t)
	install(t, m)
	for _, n := range []string{"a.gguf", "nofit.gguf"} {
		if _, err := m.SaveModel(n, bytes.NewReader(gguf(10)), 14); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	ready := func() bool { _, _, ok := m.Endpoint(); return ok }

	// Too little free memory: not started at all.
	old := memAvailable
	memAvailable = func() (uint64, bool) { return 100 << 20, true }
	m.Set(RunConfig{Model: "a.gguf"})
	waitFor(t, "memory refusal", func() bool { return m.Status().GaveUp })
	if st := m.Status(); st.Running || !strings.Contains(st.Problem, "not enough free memory") || st.Restarts != 0 {
		t.Fatalf("too little memory: %+v", st)
	}
	memAvailable = old

	// llama.cpp says it doesn't fit: stopped at once, not retried.
	m.Set(RunConfig{Model: "nofit.gguf"})
	for i := 0; i < 1800 && !(m.Status().GaveUp && !m.Status().Running); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if st := m.Status(); !st.GaveUp || st.Running {
		t.Fatalf("fit warning not acted on: %+v", st)
	}
	if st := m.Status(); !strings.Contains(st.Problem, "doesn't fit") || st.Restarts != 0 {
		t.Fatalf("fit warning: %+v", st)
	}
	time.Sleep(time.Second)
	if m.Status().Running {
		t.Fatal("restarted after the fit warning")
	}

	// A clean stop leaves no marker.
	m.Set(RunConfig{Model: "a.gguf"})
	for i := 0; i < 1800 && !ready(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !ready() {
		t.Fatalf("not ready: %+v", m.Status())
	}
	if _, err := os.Stat(m.markerFile()); err != nil {
		t.Fatal("no marker while running")
	}
	m.Stop()
	if _, err := os.Stat(m.markerFile()); err == nil {
		t.Fatal("marker left after a clean stop")
	}
}

func TestNoRestartAfterCrash(t *testing.T) {
	// EdgeTAK died while the model ran: the marker is still there.
	m := testManager(t)
	os.WriteFile(m.markerFile(), []byte("a.gguf"), 0o640)
	m.Set(RunConfig{Model: "a.gguf"})
	if st := m.Status(); !st.GaveUp || !strings.Contains(st.Problem, "wasn't started again") {
		t.Fatalf("after a crash: %+v", st)
	}
	if _, err := os.Stat(m.markerFile()); err == nil {
		t.Fatal("marker kept")
	}
	m.Retry()
	if m.Status().GaveUp {
		t.Fatal("Try again didn't clear it")
	}
	// With the model off, a stale marker is just removed.
	m2 := testManager(t)
	os.WriteFile(m2.markerFile(), []byte("a.gguf"), 0o640)
	m2.Set(RunConfig{})
	if m2.Status().GaveUp {
		t.Fatal("gave up with no model chosen")
	}
}

func TestDefaultThreads(t *testing.T) {
	n := runtime.NumCPU()
	got := DefaultThreads()
	if got < 1 || got >= max(n, 2) || (n <= 4 && got != max(1, n/2)) {
		t.Fatalf("DefaultThreads() = %d on %d CPUs", got, n)
	}
	if MemoryNeeded(1<<30, 8192) < 1<<30+512<<20 {
		t.Fatal("memory estimate too small")
	}
}
