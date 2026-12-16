package web

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/mumble"
	"github.com/brandongotak/EdgeTAK/internal/pki"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// Mumble voice (Messages → Mumble voice): a Mumble server for EdgeTAK's
// users, for the Mumble apps (Mumla on Android, Mumble on computers and
// iPhones). Installing it needs root, so the installer adds a root-owned
// helper (edgetak-mumble.service, started when <data>/mumble/request
// changes) that installs the system packages and opens the voice port;
// EdgeTAK then runs the Mumble server itself (see internal/mumble), with
// EdgeTAK's server certificate, its users and passwords, and a channel for
// each group.

const (
	mumbleDefaultPort      = 64738
	mumbleDefaultName      = "EdgeTAK"
	mumbleDefaultMaxUsers  = 100
	mumbleDefaultBandwidth = 72 // kbit/s per user: good Opus voice
	mumbleFirstUserID      = 1000
	mumbleSyncEvery        = 10 * time.Second
)

var (
	mumbleHelper     = "/usr/local/lib/edgetak/edgetak-mumble.sh"
	mumbleStatusFile = "/var/lib/edgetak-mumble/status"
)

type mumbleState struct {
	mu       sync.Mutex
	authAddr string
	icePort  int
	applied  string // the configuration the Mumble server runs with
}

// mumbleEffective fills in the defaults.
func (s *Server) mumbleEffective() store.MumbleSettings {
	x := s.Store.Mumble()
	if x.Port == 0 {
		x.Port = mumbleDefaultPort
	}
	if x.Name == "" {
		x.Name = mumbleDefaultName
	}
	if x.MaxUsers == 0 {
		x.MaxUsers = mumbleDefaultMaxUsers
	}
	if x.BandwidthKbps == 0 {
		x.BandwidthKbps = mumbleDefaultBandwidth
	}
	return x
}

func (s *Server) mumbleStart(ctx context.Context) {
	if s.Mumble == nil {
		return
	}
	if x := s.Store.Mumble(); x.Secret == "" || x.IceSecret == "" {
		s.Store.UpdateMumble(func(x *store.MumbleSettings) error {
			if x.Secret == "" {
				x.Secret = randomCode() + randomCode()
			}
			if x.IceSecret == "" {
				x.IceSecret = randomCode() + randomCode()
			}
			return nil
		})
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.Log.Error("Mumble: can't open the sign-in listener", "err", err)
		return
	}
	s.mumble.mu.Lock()
	s.mumble.authAddr = ln.Addr().String()
	s.mumble.icePort = mumble.FreeIcePort()
	s.mumble.mu.Unlock()
	srv := &http.Server{Handler: http.HandlerFunc(s.mumbleAuth), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	go func() { <-ctx.Done(); srv.Close() }()

	if err := s.mumbleApply(false); err != nil {
		s.Log.Error("Mumble: can't write the Mumble server's configuration", "err", err)
	}
	go s.Mumble.Run(ctx)
	go func() {
		t := time.NewTicker(mumbleSyncEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.mumbleSync()
			}
		}
	}()
}

// mumbleApply writes the Mumble server's configuration from the settings
// and starts, stops or (with restart, when the configuration changed)
// restarts it.
func (s *Server) mumbleApply(restart bool) error {
	x := s.mumbleEffective()
	if !x.Enabled {
		// Off: nothing to write (removing Mumble voice deletes the files).
		s.Mumble.SetEnabled(false)
		s.mumble.mu.Lock()
		s.mumble.applied = ""
		s.mumble.mu.Unlock()
		return nil
	}
	dir := s.Mumble.Dir
	if err := os.MkdirAll(filepath.Join(dir, "certs"), 0o750); err != nil {
		return err
	}
	certFile, keyFile := filepath.Join(dir, "certs", "server.crt"), filepath.Join(dir, "certs", "server.key")
	if err := s.xmppWriteCert(certFile, keyFile); err != nil {
		return err
	}
	s.mumble.mu.Lock()
	authAddr, icePort := s.mumble.authAddr, s.mumble.icePort
	s.mumble.mu.Unlock()
	welcome := x.Welcome
	if welcome == "" {
		welcome = "Welcome to " + x.Name + ". Your group's channel is the one you can enter."
		if x.Guests {
			welcome = "Welcome to " + x.Name + ". Guests talk in this top channel; EdgeTAK users can also enter their group's channel."
		}
	}
	// Guests need no server password; otherwise one nobody knows keeps
	// out everyone EdgeTAK didn't sign in.
	password := mumbleServerPassword(x.IceSecret)
	if x.Guests {
		password = ""
	}
	c := mumble.Config{Port: x.Port, Name: x.Name, Welcome: welcome, MaxUsers: x.MaxUsers, Bandwidth: x.BandwidthKbps * 1000,
		IcePort: icePort, IceSecret: x.IceSecret, Password: password, AuthURL: "http://" + authAddr + "/auth", Secret: x.Secret,
		CertFile: certFile, KeyFile: keyFile}
	if err := s.Mumble.Configure(c); err != nil {
		return err
	}
	s.mumbleSync()
	key := fmt.Sprintf("%+v", c)
	s.mumble.mu.Lock()
	prev := s.mumble.applied
	s.mumble.applied = key
	s.mumble.mu.Unlock()
	s.Mumble.SetEnabled(true)
	// Running with another configuration ("" = it wasn't running).
	if restart && prev != "" && prev != key {
		s.Mumble.Restart()
	}
	return nil
}

// mumbleServerPassword is Mumble's server password, which nobody is told:
// it keeps out everyone EdgeTAK didn't sign in.
func mumbleServerPassword(secret string) string {
	sum := sha256.Sum256([]byte("edgetak mumble server password\x00" + secret))
	return hex.EncodeToString(sum[:])
}

// mumbleGroup is the Mumble group (and channel permission) for an EdgeTAK
// group: Mumble gives some leading characters a meaning, so they get a
// prefix, and names it would read differently also a short hash.
func mumbleGroup(g string) string {
	var b strings.Builder
	for _, r := range g {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := "tak_" + b.String()
	if b.String() != g {
		sum := sha256.Sum256([]byte(g))
		name += "_" + hex.EncodeToString(sum[:3])
	}
	return name
}

// mumbleSync gives the link program the current users, groups and
// channels, and gives new users their Mumble IDs.
func (s *Server) mumbleSync() {
	if s.Mumble == nil {
		return
	}
	x := s.Store.Mumble()
	users := s.Store.Users()
	var missing []string
	for _, u := range users {
		if _, ok := x.UserIDs[u.Username]; !ok {
			missing = append(missing, u.Username)
		}
	}
	if len(missing) > 0 {
		var err error
		x, err = s.Store.UpdateMumble(func(m *store.MumbleSettings) error {
			if m.UserIDs == nil {
				m.UserIDs = map[string]int{}
			}
			next := mumbleFirstUserID
			for _, id := range m.UserIDs {
				next = max(next, id+1)
			}
			for _, name := range missing {
				if _, ok := m.UserIDs[name]; !ok {
					m.UserIDs[name] = next
					next++
				}
			}
			return nil
		})
		if err != nil {
			s.Log.Warn("Mumble: can't save user IDs", "err", err)
			return
		}
	}
	if !x.Enabled {
		return // the link only runs while Mumble voice is on
	}
	st := mumble.State{Users: map[string]mumble.User{}, Channels: []mumble.Channel{}}
	for _, u := range users {
		if u.Disabled {
			continue
		}
		st.Users[u.Username] = mumble.User{ID: x.UserIDs[u.Username], Groups: s.mumbleUserGroups(u), Admin: u.Admin}
	}
	if !x.NoGroupChannels {
		for _, g := range s.Store.Groups() {
			if g.Name != s.Cfg.AnonymousGroup {
				st.Channels = append(st.Channels, mumble.Channel{Group: mumbleGroup(g.Name), Name: g.Name})
			}
		}
	}
	if err := s.Mumble.WriteState(st); err != nil {
		s.Log.Warn("Mumble: can't write the user list", "err", err)
	}
}

// mumbleUserGroups are the Mumble groups of a user's EdgeTAK groups.
func (s *Server) mumbleUserGroups(u *store.User) []string {
	groups := []string{}
	in, out := u.Effective(s.Cfg.AnonymousGroup)
	seen := map[string]bool{}
	for _, g := range append(in, out...) {
		if g != s.Cfg.AnonymousGroup && !seen[g] {
			seen[g] = true
			groups = append(groups, mumbleGroup(g))
		}
	}
	return groups
}

// mumbleAuth answers the link program's sign-in checks.
func (s *Server) mumbleAuth(w http.ResponseWriter, r *http.Request) {
	secret := s.Store.Mumble().Secret
	got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.Method != http.MethodPost || r.URL.Path != "/auth" || !isLoopback(r.RemoteAddr) || secret == "" ||
		subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Cert     string `json:"cert"` // PEM: the device certificate EdgeTAK issued
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Mumble apps keep the name as typed: find the EdgeTAK user it means.
	name := req.Username
	_, known := s.Store.User(name)
	if !known {
		for _, o := range s.Store.Users() {
			if strings.EqualFold(o.Username, name) {
				name, known = o.Username, true
				break
			}
		}
	}
	// With guests on, any other name comes in as a guest (404: Mumble
	// takes it itself). EdgeTAK users' names still need their password,
	// so nobody can talk as them.
	guest := func() bool {
		if known || !s.Store.Mumble().Guests {
			return false
		}
		s.Log.Info("Mumble guest signed in", "name", req.Username)
		http.Error(w, "guest", http.StatusNotFound)
		return true
	}
	var u *store.User
	if req.Cert != "" && req.Password == "" {
		certUser, why := s.deviceCertUser(req.Cert)
		if certUser == "" {
			if guest() {
				return
			}
			s.Log.Info("Mumble certificate sign-in refused", "user", req.Username, "why", why)
			http.Error(w, "not authorized", http.StatusUnauthorized)
			return
		}
		u, _ = s.Store.User(certUser)
	} else {
		if guest() {
			return
		}
		if req.Password == "" {
			s.Log.Info("Mumble sign-in refused: no password", "user", req.Username)
			http.Error(w, "not authorized", http.StatusUnauthorized)
			return
		}
		// Mumble bans addresses that fail too often itself; it doesn't
		// pass the address on.
		var err error
		if u, err = s.passwordSignInFrom("", name, req.Password); err != nil {
			s.Log.Info("Mumble sign-in refused", "user", req.Username, "err", err)
			http.Error(w, "not authorized", http.StatusUnauthorized)
			return
		}
	}
	s.mumbleSync() // a new user gets an ID
	id, ok := s.Store.Mumble().UserIDs[u.Username]
	if !ok {
		http.Error(w, "try again", http.StatusServiceUnavailable)
		return
	}
	groups := s.mumbleUserGroups(u)
	if u.Admin {
		groups = append(groups, "admin")
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": u.Username, "groups": groups})
}

// deviceCertUser checks a device certificate the way the streaming port
// does (EdgeTAK's CA, not revoked, an enabled user) and returns its user,
// or "" and why not.
func (s *Server) deviceCertUser(certPEM string) (string, string) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return "", "no certificate"
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", "unreadable certificate"
	}
	pool := x509.NewCertPool()
	pool.AddCert(s.CA.Cert)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return "", "not signed by this server's CA: " + err.Error()
	}
	if s.Store.IsRevoked(pki.SerialHex(cert)) {
		return "", "revoked certificate"
	}
	u, ok := s.Store.User(cert.Subject.CommonName)
	if !ok || u.Disabled {
		return "", "no such user, or disabled: " + cert.Subject.CommonName
	}
	return u.Username, ""
}

// mumbleCanInstall reports whether the console can install the Mumble
// server here.
func (s *Server) mumbleCanInstall() (bool, string) {
	if os.Getenv("EDGETAK_CONTAINER") != "" {
		return false, "EdgeTAK runs in a container, which has no Mumble server. Run EdgeTAK with the Linux installer to use Mumble voice."
	}
	if runtime.GOOS != "linux" {
		return false, "Mumble voice works when EdgeTAK runs on Linux (Debian, Ubuntu or Raspberry Pi OS)."
	}
	if _, err := os.Stat(mumbleHelper); err != nil {
		return false, "Update EdgeTAK (or rerun the installer) to install the Mumble server from here."
	}
	return true, ""
}

// mumbleRequest asks the root helper to install the Mumble server or open
// its port.
func (s *Server) mumbleRequest(req string) error {
	if err := os.MkdirAll(s.Mumble.Dir, 0o750); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.Mumble.Dir, "request"), []byte(req+"\n"), 0o640)
}

func (s *Server) mumbleView() map[string]any {
	x := s.mumbleEffective()
	st := s.Mumble.Status()
	can, why := s.mumbleCanInstall()
	host := firstNonEmpty(s.Cfg.PublicHost, "this server's address")
	v := map[string]any{
		"settings": map[string]any{"enabled": x.Enabled, "port": x.Port, "name": x.Name, "welcome": s.Store.Mumble().Welcome,
			"max_users": x.MaxUsers, "bandwidth_kbps": x.BandwidthKbps, "group_channels": !x.NoGroupChannels, "guests": x.Guests},
		"status": st, "host": host, "public_host": s.Cfg.PublicHost,
		"can_install": can, "install_note": why,
	}
	if s.Cfg.PublicHost != "" {
		v["link"] = fmt.Sprintf("mumble://%s/?version=1.2.0", hostPortString(s.Cfg.PublicHost, x.Port))
	}
	if ist := readStatusFile(mumbleStatusFile); ist != nil {
		v["install"] = ist
	}
	if leaf := s.CA.ServerCert.Leaf; leaf != nil {
		sum := sha256.Sum256(leaf.Raw)
		v["cert_sha256"] = strings.ToUpper(hex.EncodeToString(sum[:]))
	}
	return v
}

func hostPortString(host string, port int) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// mumbleRemove stops Mumble voice, deletes its files and settings (but not
// the secrets between EdgeTAK and it) and asks the installer's helper to close
// its ports and uninstall its packages; it returns what became of those (see
// removePackages).
func (s *Server) mumbleRemove() (string, error) {
	err := s.Mumble.Remove("request")
	if _, serr := s.Store.UpdateMumble(func(x *store.MumbleSettings) error {
		*x = store.MumbleSettings{Secret: x.Secret, IceSecret: x.IceSecret}
		return nil
	}); serr != nil {
		err = errors.Join(err, serr)
	}
	s.mumble.mu.Lock()
	s.mumble.applied = ""
	s.mumble.mu.Unlock()
	return s.removePackages(s.Mumble.Dir, mumbleHelper, s.mumbleCanInstall), err
}

func (s *Server) mumbleRoutes(mux *http.ServeMux) {
	if s.Mumble == nil {
		return
	}
	mux.HandleFunc("GET /admin/api/mumble", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.mumbleView())
	}))
	mux.HandleFunc("PUT /admin/api/mumble/settings", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct {
			Enabled       bool   `json:"enabled"`
			Port          int    `json:"port"`
			Name          string `json:"name"`
			Welcome       string `json:"welcome"`
			MaxUsers      int    `json:"max_users"`
			BandwidthKbps int    `json:"bandwidth_kbps"`
			GroupChannels bool   `json:"group_channels"`
			Guests        bool   `json:"guests"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		req.Name, req.Welcome = strings.TrimSpace(req.Name), strings.TrimSpace(req.Welcome)
		switch {
		case req.Port < 1 || req.Port > 65535:
			jsonError(w, http.StatusBadRequest, "the port is from 1 to 65535")
			return
		case len(req.Name) > 80 || strings.ContainsAny(req.Name, "\r\n"):
			jsonError(w, http.StatusBadRequest, "the server name is one line of up to 80 characters")
			return
		case len(req.Welcome) > 2000:
			jsonError(w, http.StatusBadRequest, "the welcome message is up to 2000 characters")
			return
		case req.MaxUsers < 1 || req.MaxUsers > 1000:
			jsonError(w, http.StatusBadRequest, "allow from 1 to 1000 users at once")
			return
		case req.BandwidthKbps < 16 || req.BandwidthKbps > 558:
			jsonError(w, http.StatusBadRequest, "the bandwidth per user is from 16 to 558 kbit/s")
			return
		}
		if req.Enabled && s.Mumble.FindBinary() == "" {
			jsonError(w, http.StatusBadRequest, "install the Mumble server first")
			return
		}
		old := s.mumbleEffective()
		_, err := s.Store.UpdateMumble(func(x *store.MumbleSettings) error {
			x.Enabled, x.Welcome, x.NoGroupChannels, x.Guests = req.Enabled, req.Welcome, !req.GroupChannels, req.Guests
			x.Port, x.MaxUsers = zeroIf(req.Port, mumbleDefaultPort), zeroIf(req.MaxUsers, mumbleDefaultMaxUsers)
			x.BandwidthKbps = zeroIf(req.BandwidthKbps, mumbleDefaultBandwidth)
			x.Name = req.Name
			if x.Name == mumbleDefaultName {
				x.Name = ""
			}
			return nil
		})
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.mumbleApply(true); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// Open the voice port in the firewall while Mumble is on.
		if can, _ := s.mumbleCanInstall(); can && s.Mumble.FindBinary() != "" {
			fw := ""
			switch {
			case req.Enabled && (req.Port != old.Port || !old.Enabled):
				fw = fmt.Sprintf("open %d", req.Port)
			case !req.Enabled && old.Enabled:
				fw = "close"
			}
			if fw != "" {
				if err := s.mumbleRequest(fw); err != nil {
					s.Log.Warn("Mumble: can't ask for the firewall port", "err", err)
				}
			}
		}
		s.Log.Info("Mumble settings changed", "admin", id.Username, "enabled", req.Enabled, "port", req.Port, "guests", req.Guests)
		writeJSON(w, http.StatusOK, s.mumbleView())
	}))
	mux.HandleFunc("POST /admin/api/mumble/install", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if ok, why := s.mumbleCanInstall(); !ok {
			jsonError(w, http.StatusBadRequest, why)
			return
		}
		if err := s.mumbleRequest(fmt.Sprintf("install %d", s.mumbleEffective().Port)); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.Log.Info("Mumble server install requested", "admin", id.Username)
		writeJSON(w, http.StatusAccepted, s.mumbleView())
	}))
	mux.HandleFunc("POST /admin/api/mumble/remove", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		pkgs, err := s.mumbleRemove()
		s.Log.Info("Mumble voice removed", "admin", id.Username, "packages", pkgs)
		if err != nil {
			s.Log.Warn("Mumble: removing it left something behind", "err", err)
			jsonError(w, http.StatusInternalServerError, "Mumble voice was stopped, but not everything could be deleted: "+err.Error())
			return
		}
		v := s.mumbleView()
		v["removed"] = pkgs
		writeJSON(w, http.StatusOK, v)
	}))
	mux.HandleFunc("POST /admin/api/mumble/restart", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		if !s.mumbleEffective().Enabled {
			jsonError(w, http.StatusBadRequest, "Mumble voice is off")
			return
		}
		s.Mumble.Restart()
		s.Log.Info("Mumble server restarted", "admin", id.Username)
		writeJSON(w, http.StatusOK, s.mumbleView())
	}))
}
