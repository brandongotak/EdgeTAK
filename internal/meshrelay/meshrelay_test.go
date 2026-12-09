package meshrelay

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func webTarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func fakeRelease(t *testing.T, files map[string][]byte) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/"+Version+"/")
		b, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	old := DownloadBase
	DownloadBase = srv.URL + "/"
	t.Cleanup(func() { DownloadBase = old })
}

func TestInstall(t *testing.T) {
	bin := []byte("#!/bin/sh\necho meshrelay\n")
	web := webTarball(t, map[string]string{"web/index.html": "<html>", "web/js/app.js": "x", "../evil": "no", "web/../../evil2": "no"})
	fakeRelease(t, map[string][]byte{"ptt-server-test": bin, "web.tar.gz": web})
	oldWeb := webAsset
	webAsset = asset{"web.tar.gz", sum(web)}
	t.Cleanup(func() { webAsset = oldWeb })

	dir := t.TempDir()
	m := &Manager{BinDir: filepath.Join(dir, "meshrelay-bin"), DataDir: filepath.Join(dir, "meshrelay"), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if m.Installed() != "" {
		t.Fatal("installed before download")
	}
	// A wrong checksum installs nothing.
	if err := m.install(context.Background(), asset{"ptt-server-test", strings.Repeat("0", 64)}, &Progress{}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad checksum: %v", err)
	}
	if m.Installed() != "" {
		t.Fatal("installed after a bad download")
	}
	p := &Progress{}
	if err := m.install(context.Background(), asset{"ptt-server-test", sum(bin)}, p); err != nil {
		t.Fatal(err)
	}
	if m.Installed() != Version {
		t.Fatalf("installed = %q", m.Installed())
	}
	if p.Done != int64(len(bin)+len(web)) {
		t.Errorf("progress %d", p.Done)
	}
	got, _ := os.ReadFile(filepath.Join(m.BinDir, Version, binName))
	if !bytes.Equal(got, bin) {
		t.Error("binary differs")
	}
	if b, err := os.ReadFile(filepath.Join(m.BinDir, Version, "web", "js", "app.js")); err != nil || string(b) != "x" {
		t.Errorf("web file: %q %v", b, err)
	}
	for _, p := range []string{filepath.Join(dir, "evil"), filepath.Join(dir, "evil2"), filepath.Join(m.BinDir, "evil")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("tar entry escaped to %s", p)
		}
	}
	// An old version is removed by the next install.
	os.MkdirAll(filepath.Join(m.BinDir, "v0.0.1"), 0o750)
	os.MkdirAll(filepath.Join(m.BinDir, "transcribe"), 0o750)
	if err := m.install(context.Background(), asset{"ptt-server-test", sum(bin)}, &Progress{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.BinDir, "v0.0.1")); err == nil {
		t.Error("old version kept")
	}
	if _, err := os.Stat(filepath.Join(m.BinDir, "transcribe")); err != nil {
		t.Error("the speech-to-text folder was removed")
	}
}

func TestInitialPassword(t *testing.T) {
	m := &Manager{DataDir: t.TempDir()}
	if m.InitialPassword() != "" {
		t.Fatal("password without a file")
	}
	os.WriteFile(filepath.Join(m.DataDir, "initial_admin_password.txt"), []byte("admin\nabc123\n"), 0o600)
	if got := m.InitialPassword(); got != "abc123" {
		t.Fatalf("password %q", got)
	}
}

func TestNoteHidesSecrets(t *testing.T) {
	m := &Manager{}
	m.note("2026/12/08 admin password: hunter2 set")
	if strings.Contains(m.lines[0], "hunter2") {
		t.Fatalf("secret logged: %q", m.lines[0])
	}
}
