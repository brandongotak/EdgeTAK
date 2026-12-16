package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/brandongotak/EdgeTAK/internal/store"
	"github.com/brandongotak/EdgeTAK/internal/udpin"
)

// The UDP CoT input (Settings → UDP CoT input); see internal/udpin.

func (s *Server) udpInputView() map[string]any {
	v := map[string]any{"settings": s.Store.UDPInput().Normalized(s.Cfg.AnonymousGroup)}
	if s.UDPIn != nil {
		v["status"] = s.UDPIn.Status()
	}
	return v
}

func (s *Server) udpInputRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/udp-input", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.udpInputView())
	}))
	mux.HandleFunc("PUT /admin/api/udp-input", s.admin(s.udpInputPut))
}

func (s *Server) udpInputPut(w http.ResponseWriter, r *http.Request, id *identity) {
	var req store.UDPInputSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if req.Port < 0 || req.Port > 65535 {
		jsonError(w, http.StatusBadRequest, "the port is 1 to 65535")
		return
	}
	if req.Group == "" {
		req.Group = s.Cfg.AnonymousGroup
	}
	if _, ok := s.Store.Group(req.Group); !ok && req.Group != s.Cfg.AnonymousGroup {
		jsonError(w, http.StatusBadRequest, "no such group: "+req.Group)
		return
	}
	if len(req.Allow) > 64 {
		jsonError(w, http.StatusBadRequest, "at most 64 addresses or ranges")
		return
	}
	allow := []string{}
	for _, a := range req.Allow {
		if a = strings.TrimSpace(a); a == "" {
			continue
		}
		if _, ok := udpin.ParseRange(a); !ok {
			jsonError(w, http.StatusBadRequest, a+" is not an address or a range like 10.20.0.0/16")
			return
		}
		allow = append(allow, a)
	}
	req.Allow = allow
	if err := s.Store.SetUDPInput(req); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.applyUDPInput()
	s.Log.Info("UDP CoT input settings changed", "admin", id.Username, "enabled", req.Enabled, "port", req.Port, "group", req.Group, "allow", req.Allow)
	writeJSON(w, http.StatusOK, s.udpInputView())
}

// applyUDPInput restarts the input with the saved settings (after they, or
// a group they use, changed).
func (s *Server) applyUDPInput() {
	if s.UDPIn != nil {
		s.UDPIn.Apply(s.Store.UDPInput())
	}
}
