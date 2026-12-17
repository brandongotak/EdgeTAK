package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLastSeen: a web sign-in records when and from where, the Users list
// shows it, and device sightings from the same address are written at
// most every 15 minutes.
func TestLastSeen(t *testing.T) {
	s := guardServer(t)
	s.account.sessions = map[string]session{}
	s.account.limiter = newRateLimiter(10, 15*time.Minute)
	if s.sessions == nil {
		s.sessions = map[string]session{}
	}
	r := httptest.NewRequest("POST", "/api/sign-in", strings.NewReader(`{"username":"alice","password":"right-password-1"}`))
	r.RemoteAddr = "198.51.100.7:5000"
	w := httptest.NewRecorder()
	s.signIn(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	u, _ := s.Store.User("alice")
	if u.LastWeb.IP != "198.51.100.7" || time.Since(u.LastWeb.At) > time.Minute || !u.LastDevice.At.IsZero() {
		t.Fatalf("after sign-in: web %+v device %+v", u.LastWeb, u.LastDevice)
	}

	now := time.Now()
	s.Store.NoteSeen("alice", true, "10.0.0.2", now)
	s.Store.NoteSeen("alice", true, "10.0.0.2", now.Add(5*time.Minute)) // too soon: not written
	u, _ = s.Store.User("alice")
	if !u.LastDevice.At.Equal(now.UTC()) {
		t.Fatalf("repeat within 15 minutes was written: %+v", u.LastDevice)
	}
	s.Store.NoteSeen("alice", true, "10.0.0.3", now.Add(6*time.Minute)) // a new address is
	s.Store.NoteSeen("nobody", true, "10.0.0.3", now)                   // unknown users are ignored
	u, _ = s.Store.User("alice")
	if u.LastDevice.IP != "10.0.0.3" {
		t.Fatalf("new address not written: %+v", u.LastDevice)
	}
	view := newUserView(u, 0)
	data, _ := json.Marshal(view)
	if !strings.Contains(string(data), `"last_device":{"at":`) || !strings.Contains(string(data), `"ip":"198.51.100.7"`) {
		t.Fatalf("user view: %s", data)
	}
}
