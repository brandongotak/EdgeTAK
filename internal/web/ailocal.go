package web

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/brandongotak/EdgeTAK/internal/llamacpp"
)

// A local model (Server → AI, provider "Local model on this server"):
// EdgeTAK downloads llama.cpp's llama-server, keeps GGUF models the admin
// uploads or downloads, and runs the chosen one on 127.0.0.1.

// aiLocalApply starts, changes or stops the local model to match the
// settings.
func (s *Server) aiLocalApply() {
	if s.LLM == nil {
		return
	}
	set := s.Store.AI()
	if set.Provider != aiProviderLocal {
		s.LLM.Set(llamacpp.RunConfig{})
		return
	}
	s.LLM.Set(llamacpp.RunConfig{Model: set.Local.Model, Threads: set.Local.Threads, Context: set.Local.Context})
}

// aiLocalView is the local model's state, with this machine's memory and
// disk for the page's warnings.
func (s *Server) aiLocalView() map[string]any {
	st := s.LLM.Status()
	v := map[string]any{"status": st, "default_threads": llamacpp.DefaultThreads(), "disk_margin": llamacpp.DiskMargin,
		"max_model": llamacpp.MaxModelSize}
	if s.Health != nil {
		if h, ok := s.Health.Latest(); ok && h.MemTotal > 0 {
			v["mem_total"], v["mem_used"] = h.MemTotal, h.MemUsed
			v["disk_total"], v["disk_used"] = h.DiskTotal, h.DiskUsed
		}
	}
	return v
}

func (s *Server) aiLocalRoutes(mux *http.ServeMux) {
	if s.LLM == nil {
		return
	}
	mux.HandleFunc("GET /admin/api/ai/local", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.aiLocalView())
	}))
	mux.HandleFunc("POST /admin/api/ai/local/install", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if err := s.LLM.Install(); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.Log.Info("downloading llama.cpp", "admin", id.Username, "build", llamacpp.Build)
		writeJSON(w, http.StatusAccepted, s.aiLocalView())
	}))
	mux.HandleFunc("POST /admin/api/ai/local/retry", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		s.LLM.Retry()
		writeJSON(w, http.StatusOK, s.aiLocalView())
	}))
	// Upload: the file is the request body (a model is gigabytes; no form).
	mux.HandleFunc("PUT /admin/api/ai/local/models/{name}", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		name := r.PathValue("name")
		if err := llamacpp.CheckName(name); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		if r.ContentLength <= 0 {
			jsonError(w, http.StatusLengthRequired, "the upload needs its size (Content-Length)")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, llamacpp.MaxModelSize)
		m, err := s.LLM.SaveModel(name, r.Body, r.ContentLength)
		if err != nil {
			code := http.StatusBadRequest
			if strings.Contains(err.Error(), "disk") {
				code = http.StatusInsufficientStorage
			}
			jsonError(w, code, err.Error())
			return
		}
		s.Log.Info("AI model uploaded", "admin", id.Username, "model", m.Name, "size", m.Size)
		writeJSON(w, http.StatusOK, s.aiLocalView())
	}))
	mux.HandleFunc("POST /admin/api/ai/local/models/download", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct{ URL, Name string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		req.URL, req.Name = strings.TrimSpace(req.URL), strings.TrimSpace(req.Name)
		if err := s.LLM.DownloadModel(req.URL, req.Name); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.Log.Info("downloading an AI model", "admin", id.Username, "url", req.URL)
		writeJSON(w, http.StatusAccepted, s.aiLocalView())
	}))
	mux.HandleFunc("DELETE /admin/api/ai/local/download", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		s.LLM.CancelDownload()
		writeJSON(w, http.StatusOK, s.aiLocalView())
	}))
	mux.HandleFunc("DELETE /admin/api/ai/local/models/{name}", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if err := s.LLM.DeleteModel(r.PathValue("name")); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.aiLocalView())
	}))
}
