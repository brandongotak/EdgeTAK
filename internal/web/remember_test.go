package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/config"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

func TestRememberMe(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser("admin", "password123", nil, true); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	newServer := func() *Server { // a fresh process: nothing in memory
		s := &Server{Store: st, Router: router.New(log, true), Log: log, Cfg: config.Config{ServerName: "Test"},
			sessions: map[string]session{}}
		s.account.sessions = map[string]session{}
		s.account.limiter = newRateLimiter(10, 15*time.Minute)
		return s
	}
	signIn := func(s *Server, remember bool) map[string]*http.Cookie {
		t.Helper()
		body := `{"username":"admin","password":"password123","remember":` + map[bool]string{true: "true", false: "false"}[remember] + `}`
		w := httptest.NewRecorder()
		s.signIn(w, httptest.NewRequest("POST", "/account/api/login", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("sign-in = %d %s", w.Code, w.Body)
		}
		out := map[string]*http.Cookie{}
		for _, c := range w.Result().Cookies() {
			out[c.Name] = c
		}
		return out
	}
	saved := func() int {
		n := 0
		st.DeleteSessions(func(store.Session) bool { n++; return false })
		return n
	}

	s := newServer()
	plain := signIn(s, false)
	if saved() != 0 || plain[sessionCookie].MaxAge != int(sessionTTL.Seconds()) {
		t.Fatalf("a plain sign-in was saved (%d) or lasts %d s", saved(), plain[sessionCookie].MaxAge)
	}
	kept := signIn(s, true)
	if saved() != 2 || kept[sessionCookie].MaxAge != int(rememberTTL.Seconds()) || kept[accountCookie].MaxAge != int(rememberTTL.Seconds()) {
		t.Fatalf("remember me: saved %d, cookies %d/%d s", saved(), kept[sessionCookie].MaxAge, kept[accountCookie].MaxAge)
	}

	// After a restart the remembered cookies still work, the plain one doesn't,
	// and an account cookie is not an admin console session.
	s = newServer()
	if _, ok := s.lookupSession(&s.sessMu, s.sessions, kept[sessionCookie].Value, true); !ok {
		t.Fatal("remembered console session lost on restart")
	}
	if _, ok := s.lookupSession(&s.account.mu, s.account.sessions, kept[accountCookie].Value, false); !ok {
		t.Fatal("remembered account session lost on restart")
	}
	if _, ok := s.lookupSession(&s.sessMu, s.sessions, plain[sessionCookie].Value, true); ok {
		t.Fatal("a plain session survived a restart")
	}
	if _, ok := s.lookupSession(&s.sessMu, s.sessions, kept[accountCookie].Value, true); ok {
		t.Fatal("an account cookie worked as a console session")
	}

	// Signing out forgets them for good.
	r := httptest.NewRequest("POST", "/account/api/logout", nil)
	r.AddCookie(kept[sessionCookie])
	r.AddCookie(kept[accountCookie])
	s.signOut(httptest.NewRecorder(), r)
	if saved() != 0 {
		t.Fatalf("%d remembered sessions left after signing out", saved())
	}
	if _, ok := newServer().lookupSession(&s.sessMu, map[string]session{}, kept[sessionCookie].Value, true); ok {
		t.Fatal("signed-out session still works")
	}

	// Disabling or deleting the user ends them too.
	signIn(s, true)
	s.cutOff("admin")
	if saved() != 0 {
		t.Fatalf("%d remembered sessions left after cutOff", saved())
	}
}
