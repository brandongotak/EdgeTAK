package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/meshrelay"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// MeshRelay (Messages → MeshRelay): push-to-talk voice for the MeshRelay
// phone app. EdgeTAK downloads MeshRelay Server and runs it (see
// internal/meshrelay); its pages are served on their own HTTPS port by
// EdgeTAK (the enrollment port's certificate), proxied to MeshRelay on
// 127.0.0.1; and EdgeTAK links it to itself as a TAK client, with an
// account of its own whose password nobody keeps: MeshRelay enrolls with
// it once and then uses its certificate.

const (
	mrDefaultWebPort  = 8770
	mrDefaultPTTPort  = 5000
	mrDefaultCallsign = "MeshRelay Dispatch"
	mrAgency          = "default" // MeshRelay's first agency
	mrAccount         = "meshrelay"
	mrCheckEvery      = 20 * time.Second
	mrRetryLink       = 2 * time.Minute
)

var (
	mrHelper     = "/usr/local/lib/edgetak/edgetak-meshrelay.sh"
	mrStatusFile = "/var/lib/edgetak-meshrelay/status"
)

type mrState struct {
	mu       sync.Mutex
	srv      *http.Server
	srvPort  int
	srvErr   string
	link     map[string]any // MeshRelay's TAK connection, last asked
	linkErr  string
	lastTry  time.Time // the last failed attempt to link
	linking  bool
	wake     chan struct{}
	proxy    *httputil.ReverseProxy
	proxyFor string
}

// mrEffective fills in the defaults.
func (s *Server) mrEffective() store.MeshRelaySettings {
	m := s.Store.MeshRelay()
	if m.WebPort == 0 {
		m.WebPort = mrDefaultWebPort
	}
	if m.PTTPort == 0 {
		m.PTTPort = mrDefaultPTTPort
	}
	if m.Callsign == "" {
		m.Callsign = mrDefaultCallsign
	}
	return m
}

func (s *Server) mrStart(ctx context.Context) {
	if s.MeshRelay == nil {
		return
	}
	if s.Store.MeshRelay().Token == "" {
		s.Store.UpdateMeshRelay(func(m *store.MeshRelaySettings) error {
			if m.Token == "" {
				m.Token = randomToken(32)
			}
			return nil
		})
	}
	s.mr.mu.Lock()
	s.mr.wake = make(chan struct{}, 1)
	s.mr.mu.Unlock()
	go s.MeshRelay.Run(ctx)
	s.mrApply()
	go func() {
		t := time.NewTicker(mrCheckEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				s.mrServe(0)
				return
			case <-t.C:
			case <-s.mr.wake:
				// Give a just-started MeshRelay time to answer.
				for i := 0; i < 60; i++ {
					if _, ok := s.MeshRelay.Base(); ok {
						break
					}
					select {
					case <-ctx.Done():
						s.mrServe(0)
						return
					case <-time.After(time.Second):
					}
				}
			}
			s.mrCheck(ctx, false)
		}
	}()
}

func (s *Server) mrKick() {
	s.mr.mu.Lock()
	w := s.mr.wake
	s.mr.mu.Unlock()
	if w != nil {
		select {
		case w <- struct{}{}:
		default:
		}
	}
}

// mrApply starts, stops or restarts MeshRelay and its HTTPS port from the
// settings.
func (s *Server) mrApply() {
	m := s.mrEffective()
	on := m.Enabled && s.MeshRelay.Installed() != ""
	s.MeshRelay.Set(meshrelay.RunConfig{Enabled: on, PTTPort: m.PTTPort, Token: m.Token})
	if on {
		s.mrServe(m.WebPort)
	} else {
		s.mrServe(0)
	}
	if on {
		s.mrKick()
	}
}

// mrServe serves MeshRelay's pages on port (0 stops).
func (s *Server) mrServe(port int) {
	s.mr.mu.Lock()
	defer s.mr.mu.Unlock()
	if s.mr.srv != nil && s.mr.srvPort == port {
		return
	}
	if s.mr.srv != nil {
		s.mr.srv.Close()
		s.mr.srv, s.mr.srvPort = nil, 0
	}
	s.mr.srvErr = ""
	if port == 0 {
		return
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		s.mr.srvErr = fmt.Sprintf("EdgeTAK can't serve MeshRelay's pages on port %d: %v", port, err)
		s.Log.Error("MeshRelay: can't open its HTTPS port", "port", port, "err", err)
		return
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	if s.Public.Uses("enroll") {
		// The enrollment port's publicly trusted certificate.
		cfg.GetCertificate = s.Public.GetCertificate
	} else {
		cfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &s.CA.ServerCert, nil }
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.mrProxy), ReadHeaderTimeout: 15 * time.Second,
		ErrorLog: log.New(io.Discard, "", 0)}
	s.mr.srv, s.mr.srvPort = srv, port
	go srv.Serve(tls.NewListener(ln, cfg))
	s.Log.Info("MeshRelay's pages are served", "port", port)
}

// mrProxy passes browsers' requests to MeshRelay, including its
// WebSockets (dispatch console, web guests). MeshRelay's provisioning API is
// never reachable this way.
func (s *Server) mrProxy(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(strings.ToLower(path.Clean("/"+r.URL.Path)), "/api/managed") {
		http.NotFound(w, r)
		return
	}
	base, ok := s.MeshRelay.Base()
	if !ok {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "MeshRelay is starting or not running. Try again in a moment.", http.StatusServiceUnavailable)
		return
	}
	s.mr.mu.Lock()
	p := s.mr.proxy
	if p == nil || s.mr.proxyFor != base {
		target, _ := url.Parse(base)
		p = &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.SetXForwarded() // the browser's address and https
				pr.Out.Host = pr.In.Host
			},
			ErrorLog: log.New(io.Discard, "", 0),
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				http.Error(w, "MeshRelay isn't answering. Try again in a moment.", http.StatusBadGateway)
			},
		}
		s.mr.proxy, s.mr.proxyFor = p, base
	}
	s.mr.mu.Unlock()
	p.ServeHTTP(w, r)
}

// mrCheck asks MeshRelay about its TAK connection and links it to EdgeTAK
// when it has none (force: also replace one set up in its own dashboard).
func (s *Server) mrCheck(ctx context.Context, force bool) error {
	m := s.mrEffective()
	if !m.Enabled {
		return errors.New("MeshRelay is off")
	}
	if _, ok := s.MeshRelay.Base(); !ok {
		return errors.New("MeshRelay isn't running yet")
	}
	s.mr.mu.Lock()
	if s.mr.linking {
		s.mr.mu.Unlock()
		return errors.New("MeshRelay is being linked already")
	}
	s.mr.linking = true
	s.mr.mu.Unlock()
	defer func() {
		s.mr.mu.Lock()
		s.mr.linking = false
		s.mr.mu.Unlock()
	}()
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	st, err := s.MeshRelay.LinkStatus(qctx, mrAgency)
	cancel()
	if err != nil {
		s.mr.mu.Lock()
		s.mr.link, s.mr.linkErr = nil, "MeshRelay didn't answer: "+err.Error()
		s.mr.mu.Unlock()
		return err
	}
	configured, _ := st["configured"].(bool)
	managed, _ := st["managed"].(bool)
	callsign, _ := st["callsign"].(string)
	// EdgeTAK's own link, made with another callsign: link again.
	stale := configured && managed && callsign != "" && callsign != m.Callsign
	s.mr.mu.Lock()
	s.mr.link = st
	recent := time.Since(s.mr.lastTry) < mrRetryLink
	s.mr.mu.Unlock()
	if configured && !force && !stale {
		s.mr.mu.Lock()
		s.mr.linkErr = ""
		s.mr.mu.Unlock()
		return nil
	}
	if !force && recent {
		return nil // the last attempt failed a moment ago; try again later
	}
	err = s.mrLink(ctx, m, force)
	s.mr.mu.Lock()
	if err != nil {
		s.mr.linkErr, s.mr.lastTry = err.Error(), time.Now()
	} else {
		s.mr.linkErr = ""
	}
	s.mr.mu.Unlock()
	return err
}

// mrLink gives MeshRelay a fresh one-time password for its TAK account,
// lets it enroll and connect, then throws the password away: from then on
// its certificate is its only credential.
func (s *Server) mrLink(ctx context.Context, m store.MeshRelaySettings, force bool) error {
	streamPort, _ := strconv.Atoi(port(s.Addrs["tls"]))
	enrollPort, _ := strconv.Atoi(port(s.Addrs["enroll"]))
	apiPort, _ := strconv.Atoi(port(s.Addrs["https"]))
	if streamPort == 0 || enrollPort == 0 {
		return errors.New("EdgeTAK's TLS streaming and enrollment ports must be on to link MeshRelay")
	}
	host := mrLocalHost(s.Addrs["enroll"])
	trust, err := s.mrTrust(net.JoinHostPort(host, strconv.Itoa(enrollPort)))
	if err != nil {
		return err
	}
	name, err := s.mrAccount(m)
	if err != nil {
		return err
	}
	pw := randomCode() + randomCode()
	if err := s.Store.SetPassword(name, pw); err != nil {
		return err
	}
	// Whatever happens, the password doesn't outlive the enrollment.
	defer s.Store.SetPassword(name, randomCode()+randomCode())
	lctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	st, err := s.MeshRelay.Link(lctx, meshrelay.LinkRequest{AgencyID: mrAgency, Host: host, StreamPort: streamPort,
		EnrollPort: enrollPort, APIPort: apiPort, Username: name, Password: pw, Callsign: m.Callsign, TrustPEMs: trust, Force: force})
	if errors.Is(err, meshrelay.ErrLinkedByHand) {
		return errors.New("MeshRelay already has a TAK connection that someone set up in its own dashboard. Press Link again to replace it with the link to EdgeTAK.")
	}
	if err != nil {
		s.Log.Warn("MeshRelay: linking to EdgeTAK failed", "err", err)
		return fmt.Errorf("MeshRelay couldn't link to EdgeTAK: %v", err)
	}
	s.Store.UpdateMeshRelay(func(x *store.MeshRelaySettings) error { x.Linked = time.Now().UTC(); return nil })
	// Only the certificate MeshRelay just got stays valid.
	var newest store.Cert
	for _, c := range s.Store.Certs() {
		if c.CommonName == name && !c.Revoked && c.Issued.After(newest.Issued) {
			newest = c
		}
	}
	if newest.Serial != "" {
		if revoked, err := s.Store.RevokeUserCerts(name, []string{newest.Serial}); err == nil && len(revoked) > 0 {
			s.cutOffCerts(revoked)
			s.Log.Info("MeshRelay: revoked its earlier certificates", "user", name, "revoked", len(revoked))
		}
	}
	s.mr.mu.Lock()
	s.mr.link = st
	s.mr.mu.Unlock()
	s.Log.Info("MeshRelay linked to EdgeTAK", "account", name, "status", st["status"])
	return nil
}

// mrLocalHost is how MeshRelay, on this machine, reaches EdgeTAK's ports.
func mrLocalHost(addr string) string {
	h, _, _ := net.SplitHostPort(addr)
	ip := net.ParseIP(h)
	switch {
	case ip == nil || ip.IsUnspecified():
		return "127.0.0.1"
	case ip.To4() != nil:
		return ip.String()
	default:
		return "localhost" // MeshRelay takes names and IPv4 addresses only
	}
}

// mrTrust is what MeshRelay checks the enrollment port against: EdgeTAK's
// CA and the certificate the port presents (a public one, if configured).
func (s *Server) mrTrust(addr string) ([]string, error) {
	out := []string{string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.CA.Cert.Raw}))}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return nil, fmt.Errorf("can't reach EdgeTAK's enrollment port at %s: %v", addr, err)
	}
	defer conn.Close()
	for _, c := range conn.ConnectionState().PeerCertificates {
		out = append(out, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})))
	}
	return out, nil
}

// mrAccount makes (or finds) MeshRelay's TAK account, in the chosen
// groups. A user that EdgeTAK didn't make is never taken over: the account
// gets the next free name instead.
func (s *Server) mrAccount(m store.MeshRelaySettings) (string, error) {
	if m.Account != "" {
		if u, ok := s.Store.User(m.Account); ok {
			if u.Disabled {
				return "", fmt.Errorf("MeshRelay's TAK account %s is disabled; enable it on People → Users", m.Account)
			}
			return m.Account, nil
		}
	}
	name := mrAccount
	for i := 2; ; i++ {
		if _, exists := s.Store.User(name); !exists {
			break
		}
		if i > 50 {
			return "", errors.New("no free name for MeshRelay's TAK account")
		}
		name = fmt.Sprintf("%s-%d", mrAccount, i)
	}
	if _, err := s.Store.CreateUser(name, randomCode()+randomCode(), m.Groups, false); err != nil {
		return "", err
	}
	if _, err := s.Store.UpdateMeshRelay(func(x *store.MeshRelaySettings) error { x.Account = name; return nil }); err != nil {
		return "", err
	}
	s.Log.Info("MeshRelay: made its TAK account", "user", name, "groups", m.Groups)
	return name, nil
}

// mrSetGroups puts MeshRelay's TAK account in groups (both directions).
func (s *Server) mrSetGroups(name string, groups []string) error {
	_, err := s.Store.UpdateUser(name, func(u *store.User) error {
		u.Groups, u.GroupsIn, u.GroupsOut = groups, nil, nil
		return nil
	})
	if err == nil {
		s.applyUserGroups(name)
	}
	return err
}

// mrCanFirewall reports whether the console can open MeshRelay's ports in
// the system firewall.
func (s *Server) mrCanFirewall() bool {
	if os.Getenv("EDGETAK_CONTAINER") != "" || runtime.GOOS != "linux" {
		return false
	}
	_, err := os.Stat(mrHelper)
	return err == nil
}

// mrOpenPorts asks the root helper to open the phone and web ports.
func (s *Server) mrOpenPorts(m store.MeshRelaySettings) {
	s.mrFirewall(fmt.Sprintf("open %d %d\n", m.PTTPort, m.WebPort))
}

// mrFirewall hands the root helper a request: "open <phone> <web>", or
// "close" (every port it opened for MeshRelay).
func (s *Server) mrFirewall(req string) {
	if !s.mrCanFirewall() {
		return
	}
	dir := s.MeshRelay.BinDir
	os.MkdirAll(dir, 0o750)
	if err := os.WriteFile(filepath.Join(dir, "request"), []byte(req), 0o640); err != nil {
		s.Log.Warn("MeshRelay: can't ask for its firewall ports", "err", err)
	}
}

// mrRemove takes MeshRelay off this server: it stops it, deletes its program
// and data (and with recordings, its recordings), deletes the TAK account
// EdgeTAK made for it, closes its firewall ports and forgets its settings.
func (s *Server) mrRemove(recordings bool) (string, error) {
	m := s.mrEffective()
	s.mrServe(0)
	err := s.MeshRelay.Remove(recordings)
	account := ""
	if m.Account != "" {
		if _, ok := s.Store.User(m.Account); ok {
			if rerr := s.removeUser(m.Account); rerr != nil {
				err = errors.Join(err, rerr)
			} else {
				account = m.Account
			}
		}
	}
	s.mrFirewall("close\n")
	if _, serr := s.Store.UpdateMeshRelay(func(x *store.MeshRelaySettings) error {
		*x = store.MeshRelaySettings{Token: randomToken(32)}
		return nil
	}); serr != nil {
		err = errors.Join(err, serr)
	}
	s.mr.mu.Lock()
	s.mr.link, s.mr.linkErr, s.mr.lastTry, s.mr.proxy, s.mr.proxyFor = nil, "", time.Time{}, nil, ""
	s.mr.mu.Unlock()
	return account, err
}

func (s *Server) mrView(r *http.Request) map[string]any {
	m := s.mrEffective()
	st := s.MeshRelay.Status()
	host := s.Cfg.PublicHost
	if host == "" {
		host, _, _ = net.SplitHostPort(r.Host)
		if host == "" {
			host = r.Host
		}
	}
	s.mr.mu.Lock()
	link, linkErr, srvErr, linking := s.mr.link, s.mr.linkErr, s.mr.srvErr, s.mr.linking
	s.mr.mu.Unlock()
	groups := m.Groups
	if groups == nil {
		groups = []string{}
	}
	v := map[string]any{
		"status": st,
		"settings": map[string]any{"enabled": m.Enabled, "web_port": m.WebPort, "ptt_port": m.PTTPort,
			"callsign": m.Callsign, "groups": groups},
		"account":       m.Account,
		"linked":        m.Linked,
		"link":          link,
		"link_error":    linkErr,
		"linking":       linking,
		"serve_error":   srvErr,
		"dashboard_url": "https://" + net.JoinHostPort(host, strconv.Itoa(m.WebPort)) + "/",
		"container":     os.Getenv("EDGETAK_CONTAINER") != "",
		"can_firewall":  s.mrCanFirewall(),
		"public_cert":   s.Public.Uses("enroll"),
		"recordings":    s.MeshRelay.Recordings(),
	}
	if !m.Enabled || !st.Running {
		v["link"] = nil
	}
	if pw := s.MeshRelay.InitialPassword(); pw != "" && st.Running {
		v["initial_password"] = pw
	}
	if fst := readStatusFile(mrStatusFile); fst != nil {
		v["firewall"] = fst
	}
	return v
}

func (s *Server) mrRoutes(mux *http.ServeMux) {
	if s.MeshRelay == nil {
		return
	}
	mux.HandleFunc("GET /admin/api/meshrelay", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.mrView(r))
	}))
	mux.HandleFunc("PUT /admin/api/meshrelay/settings", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct {
			Enabled  bool     `json:"enabled"`
			WebPort  int      `json:"web_port"`
			PTTPort  int      `json:"ptt_port"`
			Callsign string   `json:"callsign"`
			Groups   []string `json:"groups"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		req.Callsign = strings.TrimSpace(req.Callsign)
		used := map[int]string{}
		for name, addr := range s.Addrs {
			if p, err := strconv.Atoi(port(addr)); err == nil {
				used[p] = name
			}
		}
		switch {
		case req.WebPort < 1 || req.WebPort > 65535 || req.PTTPort < 1 || req.PTTPort > 65535:
			jsonError(w, http.StatusBadRequest, "ports are from 1 to 65535")
			return
		case used[req.WebPort] != "" && req.WebPort != s.mrEffective().WebPort:
			jsonError(w, http.StatusBadRequest, fmt.Sprintf("port %d is EdgeTAK's %s port; choose another", req.WebPort, used[req.WebPort]))
			return
		case len(req.Callsign) > 40 || strings.ContainsAny(req.Callsign, "<>&\"'"):
			jsonError(w, http.StatusBadRequest, "the callsign is up to 40 characters, without < > & or quotes")
			return
		case req.Enabled && s.MeshRelay.Installed() == "":
			jsonError(w, http.StatusBadRequest, "download MeshRelay first")
			return
		}
		groups := cleanGroups(req.Groups)
		old := s.mrEffective()
		m, err := s.Store.UpdateMeshRelay(func(x *store.MeshRelaySettings) error {
			x.Enabled = req.Enabled
			x.WebPort, x.PTTPort = zeroIf(req.WebPort, mrDefaultWebPort), zeroIf(req.PTTPort, mrDefaultPTTPort)
			x.Callsign = req.Callsign
			if x.Callsign == mrDefaultCallsign {
				x.Callsign = ""
			}
			x.Groups = groups
			return nil
		})
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if m.Account != "" {
			if _, ok := s.Store.User(m.Account); ok {
				if err := s.mrSetGroups(m.Account, groups); err != nil {
					s.Log.Warn("MeshRelay: can't change its account's groups", "err", err)
				}
			}
		}
		eff := s.mrEffective()
		if eff.Enabled && (!old.Enabled || old.PTTPort != eff.PTTPort || old.WebPort != eff.WebPort) {
			s.mrOpenPorts(eff)
		}
		s.mrApply() // and the link is checked: a new callsign links again
		s.Log.Info("MeshRelay settings changed", "admin", id.Username, "enabled", eff.Enabled, "web_port", eff.WebPort,
			"ptt_port", eff.PTTPort, "groups", groups)
		writeJSON(w, http.StatusOK, s.mrView(r))
	}))
	mux.HandleFunc("POST /admin/api/meshrelay/install", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if err := s.MeshRelay.Install(); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.Log.Info("downloading MeshRelay", "admin", id.Username, "version", meshrelay.Version)
		go func() {
			// Start it once the download is in place, if it is turned on.
			for i := 0; i < 1800; i++ {
				time.Sleep(time.Second)
				if st := s.MeshRelay.Status(); st.Download == nil {
					s.mrApply()
					return
				}
			}
		}()
		writeJSON(w, http.StatusAccepted, s.mrView(r))
	}))
	mux.HandleFunc("POST /admin/api/meshrelay/restart", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if !s.mrEffective().Enabled {
			jsonError(w, http.StatusBadRequest, "MeshRelay is off")
			return
		}
		s.MeshRelay.Restart()
		s.mrKick()
		s.Log.Info("MeshRelay restarted", "admin", id.Username)
		writeJSON(w, http.StatusOK, s.mrView(r))
	}))
	mux.HandleFunc("POST /admin/api/meshrelay/link", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if err := s.mrCheck(r.Context(), true); err != nil {
			jsonError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.Log.Info("MeshRelay linked again", "admin", id.Username)
		writeJSON(w, http.StatusOK, s.mrView(r))
	}))
	mux.HandleFunc("POST /admin/api/meshrelay/firewall", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if !s.mrCanFirewall() {
			jsonError(w, http.StatusBadRequest, "open the ports in the firewall yourself")
			return
		}
		s.mrOpenPorts(s.mrEffective())
		writeJSON(w, http.StatusAccepted, s.mrView(r))
	}))
	mux.HandleFunc("POST /admin/api/meshrelay/remove", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct {
			Recordings bool `json:"recordings"`
		}
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req)
		account, err := s.mrRemove(req.Recordings)
		s.Log.Info("MeshRelay removed", "admin", id.Username, "account_deleted", account, "recordings_deleted", req.Recordings)
		if err != nil {
			s.Log.Warn("MeshRelay: removing it left something behind", "err", err)
			jsonError(w, http.StatusInternalServerError, "MeshRelay was stopped, but not everything could be deleted: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.mrView(r))
	}))
}
