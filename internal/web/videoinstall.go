package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/config"
	"github.com/brandongotak/EdgeTAK/internal/mediamtx"
)

// Installing and removing MediaMTX from the Video page, for a server set up
// without video (--no-video, or a download that failed). EdgeTAK downloads
// the same pinned MediaMTX the installer uses into <data>/mediamtx, turns
// video on in its configuration and restarts. Under the Linux installer, a
// root helper opens or closes the video ports (request "open" or "close" in
// <data>/video/request), and the choice is written to <data>/video-choice so
// the installer's later runs keep it.

const (
	videoHelper     = "/usr/local/lib/edgetak/edgetak-video.sh"
	videoStatusFile = "/var/lib/edgetak-video/status"
)

type videoInstallState struct {
	mu      sync.Mutex
	running bool
	step    string
	err     string
	done    string // "installed" or "removed": waiting for a restart
	ports   string // the firewall helper's answer
}

// videoCanInstall reports whether the console can install MediaMTX here.
func (s *Server) videoCanInstall() (bool, string) {
	if os.Getenv("EDGETAK_CONTAINER") != "" {
		return false, `The Docker image includes MediaMTX: video is on unless EDGETAK_VIDEO is set to "0". Remove that setting and recreate the container.`
	}
	if s.ConfigPath == "" {
		return false, "Rerun the installer with --video to install MediaMTX."
	}
	if err := mediamtx.Supported(); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// videoFirewall reports whether the installer's helper can open and close
// the video ports here.
func (s *Server) videoFirewall(request string) bool {
	return os.Getenv("EDGETAK_CONTAINER") == "" && runtime.GOOS == "linux" && helperCan(videoHelper, request)
}

// videoSelfRestart reports whether EdgeTAK comes back by itself after it
// stops: systemd (the installer's service) restarts it.
func (s *Server) videoSelfRestart() bool {
	return s.Restart != nil && os.Getenv("INVOCATION_ID") != ""
}

// videoOwnBinary reports whether MediaMTX is the one EdgeTAK installed in its
// data directory (which Remove deletes).
func (s *Server) videoOwnBinary() bool {
	b := s.Cfg.Video.MediaMTXBinary
	return b != "" && s.DataDir != "" && filepath.Clean(b) == filepath.Clean(mediamtx.DefaultBinary(s.DataDir))
}

// videoPorts are the ports MediaMTX and EdgeTAK's side of it need.
func videoPorts(v config.Video) (tcp, udp []string) {
	v = v.Normalized()
	tcp = []string{v.AuthAddr, v.APIAddr, v.HLSAddr, v.PlaybackAddr,
		net.JoinHostPort(v.BindHost, strconv.Itoa(v.RTSPPort)), net.JoinHostPort(v.BindHost, strconv.Itoa(v.RTMPPort))}
	udp = []string{net.JoinHostPort(v.BindHost, strconv.Itoa(v.SRTPort))}
	return
}

// videoPortsFree says which video port another program already uses.
func videoPortsFree(v config.Video) error {
	tcp, udp := videoPorts(v)
	for _, a := range tcp {
		l, err := net.Listen("tcp", a)
		if err != nil {
			return fmt.Errorf("port %s is already in use (another media server?)", a)
		}
		l.Close()
	}
	for _, a := range udp {
		c, err := net.ListenPacket("udp", a)
		if err != nil {
			return fmt.Errorf("port %s/udp is already in use (another media server?)", a)
		}
		c.Close()
	}
	return nil
}

func (s *Server) videoInstallView() map[string]any {
	can, why := s.videoCanInstall()
	v := map[string]any{"managed": false, "can_install": can, "install_note": why, "version": mediamtx.Version,
		"firewall": s.videoFirewall("open"), "self_restart": s.videoSelfRestart(), "manual": s.Cfg.Video.Enabled}
	st := &s.videoInst
	st.mu.Lock()
	v["install"] = map[string]any{"running": st.running, "step": st.step, "error": st.err, "done": st.done, "ports": st.ports}
	st.mu.Unlock()
	return v
}

func (s *Server) setVideoStep(step string) {
	s.videoInst.mu.Lock()
	s.videoInst.step = step
	s.videoInst.mu.Unlock()
}

// videoFirewallRequest asks the root helper to open or close the video
// ports and waits briefly for its answer.
func (s *Server) videoFirewallRequest(req string) string {
	if !s.videoFirewall(req) {
		return ""
	}
	dir := filepath.Join(s.DataDir, "video")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "error: " + err.Error()
	}
	before := time.Now().Add(-time.Second)
	if err := os.WriteFile(filepath.Join(dir, "request"), []byte(req+"\n"), 0o640); err != nil {
		return "error: " + err.Error()
	}
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if st := readStatusFile(videoStatusFile); st != nil && st.At.After(before) && st.State != "running" {
			return st.State + ": " + st.Message
		}
	}
	return "waiting: the firewall helper hasn't answered yet"
}

// writeVideoChoice records the console's choice for the installer.
func (s *Server) writeVideoChoice(on bool) {
	if s.DataDir == "" {
		return
	}
	c := "off\n"
	if on {
		c = "on\n"
	}
	if err := os.WriteFile(filepath.Join(s.DataDir, "video-choice"), []byte(c), 0o640); err != nil {
		s.Log.Warn("can't record the video choice for the installer", "err", err)
	}
}

// saveVideoConfig turns video on (with EdgeTAK's MediaMTX) or off in the
// configuration file; it applies when EdgeTAK restarts.
func (s *Server) saveVideoConfig(on bool) error {
	cfg, err := config.Load(s.ConfigPath)
	if err != nil {
		return err
	}
	if on {
		cfg.Video = cfg.Video.Normalized()
		cfg.Video.Enabled, cfg.Video.MediaMTXBinary = true, mediamtx.DefaultBinary(s.DataDir)
	} else {
		cfg.Video.Enabled = false
	}
	return config.Save(s.ConfigPath, cfg)
}

func (s *Server) videoFinish(done string) {
	s.videoInst.mu.Lock()
	s.videoInst.running, s.videoInst.done, s.videoInst.step = false, done, ""
	s.videoInst.mu.Unlock()
	if s.videoSelfRestart() {
		s.Log.Warn("restarting EdgeTAK for video", "change", done)
		go func() { time.Sleep(time.Second); s.Restart() }()
	}
}

func (s *Server) installMediaMTX(admin string) {
	fail := func(err error) {
		s.Log.Error("installing MediaMTX failed", "err", err)
		s.videoInst.mu.Lock()
		s.videoInst.running, s.videoInst.err, s.videoInst.step = false, err.Error(), ""
		s.videoInst.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	m := &mediamtx.Manager{Binary: mediamtx.DefaultBinary(s.DataDir), Log: s.Log, DownloadBase: s.mediamtxDownloadBase}
	if err := m.Install(ctx, mediamtx.Version, s.setVideoStep); err != nil {
		fail(err)
		return
	}
	s.setVideoStep("turning video on")
	if err := s.saveVideoConfig(true); err != nil {
		fail(err)
		return
	}
	s.writeVideoChoice(true)
	s.setVideoStep("opening the video ports")
	ports := s.videoFirewallRequest("open")
	s.videoInst.mu.Lock()
	s.videoInst.ports = ports
	s.videoInst.mu.Unlock()
	s.Log.Info("MediaMTX installed", "admin", admin, "version", mediamtx.Version, "firewall", ports)
	s.videoFinish("installed")
}

// removeMediaMTX stops MediaMTX, deletes the copy EdgeTAK installed and
// turns video off; saved feeds and recordings stay.
func (s *Server) removeMediaMTX(admin string) error {
	if err := s.saveVideoConfig(false); err != nil {
		return err
	}
	s.writeVideoChoice(false)
	if s.MediaMTX != nil {
		s.MediaMTX.Stop()
	}
	var err error
	if s.videoOwnBinary() {
		dir := filepath.Dir(mediamtx.DefaultBinary(s.DataDir))
		if rerr := os.RemoveAll(dir); rerr != nil {
			err = fmt.Errorf("video is off, but its files weren't all deleted: %w", rerr)
		}
		if s.Cfg.Video.MediaMTXConfig == "" { // the one EdgeTAK writes
			os.Remove(s.mediamtxConfigPath())
		}
	}
	ports := s.videoFirewallRequest("close")
	s.videoInst.mu.Lock()
	s.videoInst.ports, s.videoInst.err = ports, ""
	s.videoInst.mu.Unlock()
	s.Log.Info("MediaMTX removed", "admin", admin, "firewall", ports)
	s.videoFinish("removed")
	return err
}

func (s *Server) videoInstallRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/api/video/mediamtx/install", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if ok, why := s.videoCanInstall(); !ok {
			jsonError(w, http.StatusBadRequest, why)
			return
		}
		if s.Cfg.Video.Enabled {
			jsonError(w, http.StatusConflict, "video is already set up on this server")
			return
		}
		st := &s.videoInst
		st.mu.Lock()
		busy, done := st.running, st.done
		st.mu.Unlock()
		if busy {
			jsonError(w, http.StatusConflict, "MediaMTX is already being installed")
			return
		}
		if done == "installed" {
			jsonError(w, http.StatusConflict, "MediaMTX is installed: restart EdgeTAK to start it")
			return
		}
		if err := videoPortsFree(s.Cfg.Video); err != nil {
			jsonError(w, http.StatusConflict, err.Error())
			return
		}
		st.mu.Lock()
		st.running, st.step, st.err, st.done, st.ports = true, "starting", "", "", ""
		st.mu.Unlock()
		go s.installMediaMTX(id.Username)
		writeJSON(w, http.StatusAccepted, s.videoInstallView())
	}))
	mux.HandleFunc("POST /admin/api/video/mediamtx/remove", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if os.Getenv("EDGETAK_CONTAINER") != "" {
			jsonError(w, http.StatusBadRequest, `In Docker, set EDGETAK_VIDEO to "0" to turn video off.`)
			return
		}
		if s.MediaMTX == nil || !s.videoOwnBinary() || s.ConfigPath == "" {
			jsonError(w, http.StatusBadRequest, "EdgeTAK didn't install this server's MediaMTX, so it doesn't remove it")
			return
		}
		if s.MediaMTX.Status(r.Context()).Update.Running {
			jsonError(w, http.StatusConflict, "an update is running")
			return
		}
		err := s.removeMediaMTX(id.Username)
		v := s.videoInstallView()
		if err != nil {
			v["warning"] = err.Error()
		}
		writeJSON(w, http.StatusOK, v)
	}))
}
