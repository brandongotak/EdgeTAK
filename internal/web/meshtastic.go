package web

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/brandongotak/EdgeTAK/internal/meshtastic"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// The Meshtastic gateway (Settings → Meshtastic gateway): a Meshtastic
// LoRa radio on one side, EdgeTAK's groups on the other; see
// internal/meshtastic.

func (s *Server) meshtasticView() map[string]any {
	v := map[string]any{
		"settings":         s.Store.Meshtastic().Normalized(s.Cfg.AnonymousGroup),
		"serial_devices":   meshtastic.SerialDevices(),
		"serial_supported": meshtastic.SerialSupported,
		"container":        os.Getenv("EDGETAK_CONTAINER") != "",
	}
	if s.Meshtastic != nil {
		v["status"] = s.Meshtastic.Status()
	}
	return v
}

func (s *Server) meshtasticRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/meshtastic", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.meshtasticView())
	}))
	mux.HandleFunc("PUT /admin/api/meshtastic", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req store.MeshtasticSettings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		if req.Group == "" {
			req.Group = s.Cfg.AnonymousGroup
		}
		for _, g := range append([]string{req.Group}, req.ToMesh...) {
			if _, ok := s.Store.Group(g); !ok && g != s.Cfg.AnonymousGroup {
				jsonError(w, http.StatusBadRequest, "no such group: "+g)
				return
			}
		}
		if req.ToMesh == nil {
			req.ToMesh = []string{}
		}
		req.Address, req.Device = strings.TrimSpace(req.Address), strings.TrimSpace(req.Device)
		switch {
		case req.Connection != "tcp" && req.Connection != "serial":
			jsonError(w, http.StatusBadRequest, "connect over the network (tcp) or USB (serial)")
			return
		case req.Connection == "serial" && !meshtastic.SerialSupported:
			jsonError(w, http.StatusBadRequest, "a radio on USB works on Linux; here, connect to the radio over Wi-Fi or Ethernet instead")
			return
		case req.Connection == "serial" && req.Device != "" && !strings.HasPrefix(req.Device, "/dev/"):
			jsonError(w, http.StatusBadRequest, "the USB device is a path under /dev, such as /dev/ttyUSB0")
			return
		case req.Enabled && req.Connection == "serial" && req.Device == "":
			jsonError(w, http.StatusBadRequest, "choose the radio's USB device")
			return
		case req.Enabled && req.Connection == "tcp" && req.Address == "":
			jsonError(w, http.StatusBadRequest, "enter the radio's address, such as 192.168.1.50")
			return
		case req.Channel < 0 || req.Channel > 7:
			jsonError(w, http.StatusBadRequest, "the channel is 0 (primary) to 7")
			return
		case req.PositionSeconds < 0 || req.PositionSeconds > 86400:
			jsonError(w, http.StatusBadRequest, "positions can be sent every 30 to 86400 seconds")
			return
		case req.PositionSeconds > 0 && req.PositionSeconds < 30:
			jsonError(w, http.StatusBadRequest, "positions can be sent every 30 to 86400 seconds: LoRa is slow")
			return
		}
		if req.Connection == "tcp" && req.Address != "" {
			host := req.Address
			if h, _, err := net.SplitHostPort(req.Address); err == nil {
				host = h
			}
			if host == "" || strings.ContainsAny(host, " /?#@") {
				jsonError(w, http.StatusBadRequest, "the radio's address is a host name or IP address, optionally with :port")
				return
			}
		}
		if err := s.Store.SetMeshtastic(req); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.applyMeshtastic()
		s.Log.Info("Meshtastic gateway settings changed", "admin", id.Username, "enabled", req.Enabled, "connection", req.Connection,
			"group", req.Group, "to_mesh", req.ToMesh)
		writeJSON(w, http.StatusOK, s.meshtasticView())
	}))
}

// applyMeshtastic restarts the gateway with the saved settings (after a
// change, or a group it uses was renamed or deleted).
func (s *Server) applyMeshtastic() {
	if s.Meshtastic != nil {
		s.Meshtastic.Apply(s.Store.Meshtastic())
	}
}
