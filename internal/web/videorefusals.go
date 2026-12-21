package web

import (
	"sync"
	"time"
)

// Refused video streams go to the Server log with the reason, so an admin
// can see why an app such as TAK ICU can't publish. Two things keep it
// quiet: the same refusal is logged at most once a minute, and a refusal
// without a login waits a few seconds first, because RTSP and RTMP clients
// that have a login try without it, get asked for it and connect.

const (
	refusalEvery = time.Minute
	refusalWait  = 4 * time.Second
)

// videoRefusalDelay is how long a refusal without a login waits (tests).
var videoRefusalDelay = refusalWait

type videoRefusals struct {
	mu      sync.Mutex
	logged  map[string]time.Time   // ip|action|path|why -> last logged
	pending map[string]*time.Timer // ip|path -> waiting refusal without a login
}

func (s *Server) noteVideoRefusal(req mediamtxAuth, why string) {
	if req.User == internalVideoUser {
		return
	}
	r := &s.videoRefusals
	key := req.IP + "|" + req.Action + "|" + req.Path + "|" + why
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if t, ok := r.logged[key]; ok && now.Sub(t) < refusalEvery {
		return
	}
	if r.logged == nil {
		r.logged, r.pending = map[string]time.Time{}, map[string]*time.Timer{}
	}
	if len(r.logged) > 1000 {
		for k, t := range r.logged {
			if now.Sub(t) > refusalEvery {
				delete(r.logged, k)
			}
		}
	}
	logIt := func() {
		s.Log.Warn("video stream refused", "action", req.Action, "path", req.Path, "why", why,
			"protocol", req.Protocol, "ip", req.IP, "user", req.User)
	}
	if req.User != "" {
		r.logged[key] = now
		logIt()
		return
	}
	pk := req.IP + "|" + req.Path
	if _, waiting := r.pending[pk]; waiting {
		return
	}
	r.pending[pk] = time.AfterFunc(videoRefusalDelay, func() {
		r.mu.Lock()
		_, still := r.pending[pk]
		delete(r.pending, pk)
		if still {
			r.logged[key] = time.Now()
		}
		r.mu.Unlock()
		if still {
			logIt()
		}
	})
}

// noteVideoAllowed drops a waiting refusal: the client logged in after all.
func (s *Server) noteVideoAllowed(req mediamtxAuth) {
	r := &s.videoRefusals
	pk := req.IP + "|" + req.Path
	r.mu.Lock()
	if t, ok := r.pending[pk]; ok {
		t.Stop()
		delete(r.pending, pk)
	}
	r.mu.Unlock()
}
