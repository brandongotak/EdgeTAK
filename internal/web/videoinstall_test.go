package web

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/config"
	"github.com/brandongotak/EdgeTAK/internal/mediamtx"
)

// fakeMediaMTXRelease serves a MediaMTX release whose "binary" is this test
// program (built for this machine, so it passes the architecture check).
func fakeMediaMTXRelease(t *testing.T) *httptest.Server {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	asset := "mediamtx_" + mediamtx.Version + "_"
	if runtime.GOOS == "windows" {
		asset += "windows_amd64.zip"
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("mediamtx.exe")
		w.Write(bin)
		zw.Close()
	} else {
		arch := runtime.GOARCH
		if arch == "arm" {
			t.Skip("32-bit ARM picks armv6 or armv7 from the CPU")
		}
		asset += runtime.GOOS + "_" + arch + ".tar.gz"
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		tw.WriteHeader(&tar.Header{Name: "mediamtx", Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg})
		tw.Write(bin)
		tw.Close()
		gz.Close()
	}
	arc := buf.Bytes()
	sum := sha256.Sum256(arc)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "/bluenviron/mediamtx/releases/download/" + mediamtx.Version + "/"
		switch r.URL.Path {
		case base + "checksums.sha256":
			w.Write([]byte(hex.EncodeToString(sum[:]) + " *" + asset + "\n"))
		case base + asset:
			w.Write(arc)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestVideoInstall: the Video page installs EdgeTAK's MediaMTX and turns
// video on, and Remove deletes it and turns video off.
func TestVideoInstall(t *testing.T) {
	t.Setenv("EDGETAK_CONTAINER", "")
	t.Setenv("INVOCATION_ID", "") // no restart in tests
	s := guardServer(t)
	s.DataDir = t.TempDir()
	s.ConfigPath = filepath.Join(s.DataDir, "config.json")
	if err := config.Save(s.ConfigPath, config.Default()); err != nil {
		t.Fatal(err)
	}
	s.mediamtxDownloadBase = fakeMediaMTXRelease(t).URL

	v := s.videoInstallView()
	if v["can_install"] != true || v["self_restart"] != false || v["firewall"] != false {
		t.Fatalf("view before: %v", v)
	}
	s.videoInst.running = true
	s.installMediaMTX("admin")
	inst := s.videoInstallView()["install"].(map[string]any)
	if inst["error"] != "" || inst["done"] != "installed" || inst["running"] != false {
		t.Fatalf("install: %v", inst)
	}
	bin := mediamtx.DefaultBinary(s.DataDir)
	if b, _ := os.ReadFile(bin + ".version"); strings.TrimSpace(string(b)) != mediamtx.Version {
		t.Errorf("version file %q", b)
	}
	if fi, err := os.Stat(bin); err != nil || fi.Size() == 0 {
		t.Errorf("binary: %v", err)
	}
	cfg, _ := config.Load(s.ConfigPath)
	if !cfg.Video.Enabled || cfg.Video.MediaMTXBinary != bin {
		t.Errorf("config after install: %+v", cfg.Video)
	}
	if b, _ := os.ReadFile(filepath.Join(s.DataDir, "video-choice")); string(b) != "on\n" {
		t.Errorf("choice %q", b)
	}

	// After the restart, video runs EdgeTAK's MediaMTX; Remove takes it off.
	s.Cfg = cfg
	s.videoInst = videoInstallState{}
	if !s.videoOwnBinary() {
		t.Fatal("not recognised as EdgeTAK's own MediaMTX")
	}
	s.MediaMTX = &mediamtx.Manager{Binary: bin, Log: s.Log}
	if err := s.removeMediaMTX("admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(bin)); !os.IsNotExist(err) {
		t.Errorf("MediaMTX folder still there: %v", err)
	}
	cfg, _ = config.Load(s.ConfigPath)
	if cfg.Video.Enabled {
		t.Error("video still on")
	}
	if b, _ := os.ReadFile(filepath.Join(s.DataDir, "video-choice")); string(b) != "off\n" {
		t.Errorf("choice %q", b)
	}
	if st, ok := s.mediamtxStatus(t.Context()).(map[string]any); !ok || st["managed"] != false {
		t.Errorf("status after remove: %v", st)
	}

	// A MediaMTX EdgeTAK didn't install isn't removed.
	s.Cfg.Video.MediaMTXBinary = "/usr/bin/mediamtx"
	if s.videoOwnBinary() {
		t.Error("someone else's MediaMTX counted as EdgeTAK's")
	}
}

// TestVideoInstallRefused: Docker and taken ports.
func TestVideoInstallRefused(t *testing.T) {
	s := guardServer(t)
	s.ConfigPath = "x"
	t.Setenv("EDGETAK_CONTAINER", "1")
	if ok, why := s.videoCanInstall(); ok || !strings.Contains(why, "EDGETAK_VIDEO") {
		t.Errorf("container: %v %q", ok, why)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	v := config.Video{AuthAddr: l.Addr().String(), APIAddr: "127.0.0.1:0", HLSAddr: "127.0.0.1:0", PlaybackAddr: "127.0.0.1:0",
		BindHost: "127.0.0.1", RTSPPort: 1, RTMPPort: 1, SRTPort: 1}
	if err := videoPortsFree(v); err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Errorf("taken port: %v", err)
	}
}
