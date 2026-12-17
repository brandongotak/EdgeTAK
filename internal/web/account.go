package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/audit"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// Account self-service: every user (not only admins) can sign in at
// /account to change their password, get connection packages, and see and
// revoke their own devices' certificates.
//
// Account sessions are separate from admin console sessions: their cookie
// is scoped to /account and only accepted by the /account/api routes, so
// signing in here never grants the admin API or the TAK (Marti) API.

const (
	accountCookie = "edgetak_account"
	accountTTL    = 12 * time.Hour
	// rememberTTL is how long a "Remember me" sign-in lasts. Those sessions
	// are also saved (as hashes) so a restart or update keeps them.
	rememberTTL = 30 * 24 * time.Hour
)

type accountState struct {
	mu       sync.Mutex
	sessions map[string]session
	limiter  *rateLimiter // failed sign-ins per address
}

func isAccountPath(p string) bool { return p == "/account" || strings.HasPrefix(p, "/account/") }

func (s *Server) accountRoutes(mux *http.ServeMux) {
	s.account.mu.Lock()
	if s.account.sessions == nil {
		s.account.sessions = map[string]session{}
		s.account.limiter = newRateLimiter(10, 15*time.Minute)
	}
	s.account.mu.Unlock()

	serve := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, staticSub(), name)
		}
	}
	// One sign-in page for everyone, at the root of the HTTPS ports.
	mux.HandleFunc("GET /{$}", serve("login.html"))
	mux.HandleFunc("GET /account", serve("account.html"))
	mux.HandleFunc("GET /account/{$}", serve("account.html"))
	mux.HandleFunc("GET /account/api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"server_name": s.Cfg.ServerName, "host": s.deviceHost(r),
			"quick_connect": s.Public.Info()["mode"] != "off", "streaming_port": port(s.Addrs["tls"]),
			"signup": s.Store.Registration().Mode != "off", "logo": s.logoVersion()})
	})
	mux.HandleFunc("POST /account/api/login", s.signIn)
	mux.HandleFunc("POST /account/api/logout", s.signOut)
	mux.HandleFunc("GET /account/api/me", s.accountAuth(s.accountMe))
	mux.HandleFunc("POST /account/api/password", s.accountAuth(s.accountPassword))
	mux.HandleFunc("GET /account/api/package", s.accountAuth(func(w http.ResponseWriter, r *http.Request, u *store.User, _ string) {
		s.ownPackage(w, r, s.fromUser(u))
	}))
	mux.HandleFunc("POST /account/api/certs/{serial}/revoke", s.accountAuth(s.accountRevoke))
	// A QR code that sets up one device, made when the user asks for it.
	mux.HandleFunc("POST /account/api/qr", s.accountAuth(func(w http.ResponseWriter, r *http.Request, u *store.User, _ string) {
		host := s.deviceHost(r)
		var req struct {
			Replace bool `json:"replace"`
		}
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req)
		if req.Replace && s.sharedEventAccount(u.Username) {
			jsonError(w, http.StatusBadRequest, "this is a shared account; its devices can't be replaced one by one")
			return
		}
		code, c, err := s.newEnrollCode(u.Username, 1, true, req.Replace, "", host, u.Username)
		if err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		if s.Audit != nil {
			s.Audit.Add(audit.Entry{Actor: u.Username, IP: clientIP(r), Action: "Made a quick-connect QR code", Target: u.Username,
				Details: map[bool]string{false: "on the account page", true: "on the account page, to replace their devices"}[req.Replace]})
		}
		writeJSON(w, http.StatusOK, map[string]any{"link": s.qrLink(host, u.Username, code), "expires": c.Expires})
	}))
}

// forgetInitialPassword deletes the first-run password file once the admin
// account's password has been changed: it no longer works, and shouldn't
// sit on disk.
func (s *Server) forgetInitialPassword(username string) {
	if username == "admin" && s.DataDir != "" {
		if os.Remove(filepath.Join(s.DataDir, "initial-admin-password.txt")) == nil {
			s.Log.Info("removed initial-admin-password.txt: the admin password was changed")
		}
	}
}

// accountAuth requires an account session. State-changing requests also need
// the custom header, which cross-site pages cannot send.
func (s *Server) accountAuth(h func(w http.ResponseWriter, r *http.Request, u *store.User, token string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(accountCookie)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
			return
		}
		sess, ok := s.lookupSession(&s.account.mu, s.account.sessions, c.Value, false)
		u, exists := s.Store.User(sess.username)
		if !ok || !exists || u.Disabled {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
			return
		}
		if !safeMethod(r.Method) && r.Header.Get(csrfHeader) == "" {
			jsonError(w, http.StatusForbidden, "missing "+csrfHeader+" header")
			return
		}
		h(w, r, u, c.Value)
	}
}

// signIn is the one sign-in for everyone (the page at /, the console and
// the account page). Every user gets an account session; administrators
// also get an admin console session.
func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username, Password, Code string
		Remember                 bool
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ip := clientIP(r)
	if !s.account.limiter.allow(ip) {
		jsonError(w, http.StatusTooManyRequests, "too many failed sign-ins; wait a few minutes")
		return
	}
	u, err := s.passwordSignIn(r, req.Username, req.Password)
	if errors.Is(err, errBlocked) {
		jsonError(w, http.StatusTooManyRequests, "too many failed sign-ins from this address; try again later")
		return
	}
	if err != nil {
		time.Sleep(500 * time.Millisecond)
		s.Log.Warn("sign-in failed", "user", req.Username, "remote", r.RemoteAddr)
		s.auditEvent(r, truncate(req.Username, 64), "Sign-in failed", "", true)
		jsonError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if u.TwoFactor() && !s.secondFactor(w, r, u.Username, req.Code) {
		if req.Code != "" {
			s.signInFailed(r, u.Username) // a wrong code counts like a wrong password
		}
		return
	}
	s.account.limiter.refund(ip)
	s.Store.NoteSeen(u.Username, false, ip, time.Now())
	ttl := accountTTL
	if req.Remember {
		ttl = rememberTTL
	}
	s.startSession(w, r, &s.account.mu, s.account.sessions, accountCookie, "/account", u.Username, false, ttl, req.Remember)
	console := u.Admin || u.Viewer
	if console {
		ttl := sessionTTL
		if req.Remember {
			ttl = rememberTTL
		}
		s.startSession(w, r, &s.sessMu, s.sessions, sessionCookie, "/", u.Username, true, ttl, req.Remember)
	}
	s.Log.Info("sign-in", "user", u.Username, "admin", u.Admin, "remote", r.RemoteAddr)
	what := "Signed in"
	if u.Admin {
		what = "Signed in (administrator)"
	} else if u.Viewer {
		what = "Signed in (read-only administrator)"
	}
	s.auditEvent(r, u.Username, what, "", false)
	writeJSON(w, http.StatusOK, map[string]any{"username": u.Username, "admin": console})
}

// signOut ends both the account and the admin console session.
func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	gone := map[string]bool{}
	if c, err := r.Cookie(accountCookie); err == nil {
		s.account.mu.Lock()
		delete(s.account.sessions, c.Value)
		s.account.mu.Unlock()
		gone[hashCode(c.Value)] = true
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessMu.Lock()
		delete(s.sessions, c.Value)
		s.sessMu.Unlock()
		gone[hashCode(c.Value)] = true
	}
	if len(gone) > 0 {
		_ = s.Store.DeleteSessions(func(x store.Session) bool { return gone[x.Hash] })
	}
	http.SetCookie(w, &http.Cookie{Name: accountCookie, Value: "", Path: "/account", MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) accountMe(w http.ResponseWriter, r *http.Request, u *store.User, _ string) {
	in, out := u.Effective(s.Cfg.AnonymousGroup)
	devices := []clientView{}
	for _, c := range s.Router.Clients() {
		if c.Username != u.Username {
			continue
		}
		uid, cs := c.Identity()
		v := clientView{ID: c.ID, UID: uid, Callsign: cs, Transport: c.Transport, ConnectedAt: c.ConnectedAt, LastSeen: c.LastSeen()}
		if sa := c.LastSA(); sa != nil {
			fillSA(&v, sa)
		}
		devices = append(devices, v)
	}
	certs := []clientCertView{}
	rep := s.certReport()
	for _, c := range rep.Certs {
		if c.CommonName == u.Username {
			certs = append(certs, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username": u.Username, "admin": u.Admin || u.Viewer, "two_factor": u.TwoFactor(), "groups_in": in, "groups_out": out, "directory": u.Source == "ldap",
		"devices": devices, "certs": certs, "warn_days": rep.WarnDays,
	})
}

func (s *Server) accountPassword(w http.ResponseWriter, r *http.Request, u *store.User, token string) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if u.Source == "ldap" {
		jsonError(w, http.StatusBadRequest, "you sign in with your organization's directory password; change it there")
		return
	}
	if _, ok := s.authenticate(u.Username, req.Current); !ok {
		time.Sleep(500 * time.Millisecond)
		jsonError(w, http.StatusForbidden, "your current password is wrong")
		return
	}
	if len(req.New) < 8 {
		jsonError(w, http.StatusBadRequest, "the new password must be at least 8 characters")
		return
	}
	if req.New == req.Current {
		jsonError(w, http.StatusBadRequest, "choose a password different from your current one")
		return
	}
	if err := s.Store.SetPassword(u.Username, req.New); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.forgetInitialPassword(u.Username)
	// Sign out everywhere else: other account and admin console sessions.
	s.account.mu.Lock()
	for k, v := range s.account.sessions {
		if v.username == u.Username && k != token {
			delete(s.account.sessions, k)
		}
	}
	s.account.mu.Unlock()
	s.sessMu.Lock()
	for k, v := range s.sessions {
		if v.username == u.Username {
			delete(s.sessions, k)
		}
	}
	s.sessMu.Unlock()
	keep := hashCode(token)
	_ = s.Store.DeleteSessions(func(x store.Session) bool {
		return x.Username == u.Username && (x.Admin || x.Hash != keep)
	})
	s.Log.Info("user changed their password", "user", u.Username, "remote", r.RemoteAddr)
	w.WriteHeader(http.StatusNoContent)
}

// accountRevoke revokes one of the user's own certificates, for a lost or
// replaced device.
func (s *Server) accountRevoke(w http.ResponseWriter, r *http.Request, u *store.User, _ string) {
	serial := r.PathValue("serial")
	own := false
	for _, c := range s.Store.Certs() {
		if c.Serial == serial && c.CommonName == u.Username {
			own = true
		}
	}
	if !own {
		jsonError(w, http.StatusNotFound, "certificate not found")
		return
	}
	if err := s.Store.RevokeCert(serial); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, c := range s.Router.Clients() {
		if c.CertSerial == serial {
			c.Close()
		}
	}
	s.Log.Info("user revoked their certificate", "user", u.Username, "serial", serial)
	w.WriteHeader(http.StatusNoContent)
}

// startSession signs a browser in: a random cookie, remembered in memory
// and, for "Remember me", saved as a hash so it outlives a restart.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, mu *sync.Mutex, sessions map[string]session,
	cookie, path, username string, admin bool, ttl time.Duration, remember bool) {
	now := time.Now()
	token := randomToken(32)
	mu.Lock()
	for k, v := range sessions {
		if now.After(v.expires) {
			delete(sessions, k)
		}
	}
	sessions[token] = session{username: username, expires: now.Add(ttl)}
	mu.Unlock()
	if remember {
		if err := s.Store.AddSession(store.Session{Hash: hashCode(token), Username: username, Admin: admin, Expires: now.Add(ttl)}); err != nil {
			s.Log.Warn("could not save the remembered sign-in", "err", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookie, Value: token, Path: path, HttpOnly: true, Secure: r.TLS != nil,
		SameSite: http.SameSiteStrictMode, MaxAge: int(ttl.Seconds()),
	})
}

// lookupSession finds a live session by its cookie, falling back to the
// saved "Remember me" sign-ins (after a restart).
func (s *Server) lookupSession(mu *sync.Mutex, sessions map[string]session, token string, admin bool) (session, bool) {
	now := time.Now()
	mu.Lock()
	defer mu.Unlock()
	sess, ok := sessions[token]
	if ok && now.After(sess.expires) {
		delete(sessions, token)
		return session{}, false
	}
	if ok {
		return sess, true
	}
	if saved, found := s.Store.SessionByHash(hashCode(token), admin); found {
		sess = session{username: saved.Username, expires: saved.Expires}
		sessions[token] = sess
		return sess, true
	}
	return session{}, false
}
