// Package doctor checks an EdgeTAK installation: that it answers, that its
// ports are listening and open in the firewall, that its public address
// resolves to it, that its certificate is valid for that address, that the
// clock is synchronized and that there is disk space. The installer runs it
// at the end (edgetak -check); an administrator can run it any time.
package doctor

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/config"
)

// Status of one check.
const (
	OK   = "ok"
	Warn = "warn"
	Fail = "fail"
	Skip = "skip"
)

// Result is one check's outcome. Fix, when set, says what to do about it.
type Result struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Checker holds what the checks look at. The function fields default to
// the real system; tests replace them.
type Checker struct {
	Cfg     config.Config
	DataDir string

	// Command runs a program and returns its output (default: exec).
	Command func(ctx context.Context, name string, args ...string) (string, error)
	// LookupHost resolves a name (default: net.DefaultResolver).
	LookupHost func(ctx context.Context, host string) ([]string, error)
	// LocalAddrs are this machine's addresses (default: its interfaces).
	LocalAddrs func() []net.IP
	// Root reports whether the check runs as root (default: euid 0).
	Root func() bool
	// FreeBytes is the free space on the data directory's disk.
	FreeBytes func(path string) (uint64, error)
	// Roots verifies public certificates (default: the system's).
	Roots *x509.CertPool
}

// Port is one listening port EdgeTAK should have.
type Port struct {
	Name  string // what it's for
	Addr  string // listen address, ":8089"
	UDP   bool
	Probe bool // dial it to see that it listens (TCP only)
}

// dbSettings are the few database settings that decide which ports are on.
type dbSettings struct {
	PlainTCPOff bool `json:"plain_tcp_off"`
	PlainTCPOn  bool `json:"plain_tcp_on"`
	UDPInput    struct {
		Enabled bool `json:"enabled"`
		Port    int  `json:"port"`
	} `json:"udp_input"`
	Federation struct {
		ListenEnabled bool `json:"listen_enabled"`
		ListenPort    int  `json:"listen_port"`
	} `json:"federation"`
}

func (c *Checker) defaults() {
	if c.Command == nil {
		c.Command = func(ctx context.Context, name string, args ...string) (string, error) {
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return string(out), err
		}
	}
	if c.LookupHost == nil {
		c.LookupHost = net.DefaultResolver.LookupHost
	}
	if c.LocalAddrs == nil {
		c.LocalAddrs = localAddrs
	}
	if c.Root == nil {
		c.Root = func() bool { return os.Geteuid() == 0 }
	}
	if c.FreeBytes == nil {
		c.FreeBytes = freeBytes
	}
}

// Ports lists the ports EdgeTAK listens on with this configuration.
func (c *Checker) Ports() []Port {
	var db dbSettings
	if data, err := os.ReadFile(filepath.Join(c.DataDir, "db.json")); err == nil {
		json.Unmarshal(data, &db)
	}
	cfg := c.Cfg
	var ps []Port
	add := func(name, addr string, udp, probe bool) {
		if addr != "" {
			ps = append(ps, Port{name, addr, udp, probe})
		}
	}
	// Plain TCP as the server decides it (see app.Start).
	tcp := ""
	if cfg.TCPAddr == "" {
		if db.PlainTCPOn {
			tcp = config.Default().TCPAddr
		}
	} else if !db.PlainTCPOff {
		tcp = cfg.TCPAddr
	}
	add("Plain CoT (TCP)", tcp, false, true)
	add("CoT over TLS", cfg.TLSAddr, false, true)
	add("Console and Marti API (HTTPS)", cfg.HTTPSAddr, false, true)
	add("Certificate enrollment", cfg.EnrollAddr, false, true)
	add("Plain Marti API (HTTP)", cfg.HTTPAddr, false, true)
	if cfg.PublicCert.Mode == "letsencrypt" {
		add("Let's Encrypt validation", cfg.PublicCert.Normalized(cfg.PublicHost).ACMEHTTPAddr, false, false)
	}
	if tt := cfg.TerraTAK.Normalized(); tt.Enabled {
		add("TerraTAK web app", tt.Addr, false, true)
	}
	if db.UDPInput.Enabled {
		p := db.UDPInput.Port
		if p == 0 {
			p = 8087
		}
		add("UDP CoT input", ":"+strconv.Itoa(p), true, false)
	}
	if db.Federation.ListenEnabled {
		p := db.Federation.ListenPort
		if p == 0 {
			p = 9001
		}
		add("Federation", ":"+strconv.Itoa(p), false, true)
	}
	if v := cfg.Video.Normalized(); v.Enabled {
		add("Video (RTSP)", ":"+strconv.Itoa(v.RTSPPort), false, false)
		add("Video (RTMP)", ":"+strconv.Itoa(v.RTMPPort), false, false)
		add("Video (SRT)", ":"+strconv.Itoa(v.SRTPort), true, false)
		if v.RTSPSPort > 0 {
			add("Video (RTSPS)", ":"+strconv.Itoa(v.RTSPSPort), false, false)
		}
		if v.RTMPSPort > 0 {
			add("Video (RTMPS)", ":"+strconv.Itoa(v.RTMPSPort), false, false)
		}
	}
	return ps
}

// Run runs every check.
func (c *Checker) Run(ctx context.Context) []Result {
	c.defaults()
	ports := c.Ports()
	out := []Result{c.answers(ctx)}
	out = append(out, c.listening(ctx, ports)...)
	out = append(out, c.firewall(ctx, ports), c.address(ctx), c.certificate(ctx), c.clock(ctx), c.disk(), c.initialPassword())
	return out
}

// Failed reports whether any result failed.
func Failed(rs []Result) bool {
	return slices.ContainsFunc(rs, func(r Result) bool { return r.Status == Fail })
}

// Print writes the results for a terminal.
func Print(w io.Writer, rs []Result) {
	width := 0
	for _, r := range rs {
		width = max(width, len(r.Name))
	}
	for _, r := range rs {
		fmt.Fprintf(w, "  %-4s  %-*s  %s\n", r.Status, width, r.Name, r.Detail)
		if r.Fix != "" {
			fmt.Fprintf(w, "        %-*s  -> %s\n", width, "", r.Fix)
		}
	}
}

// dialHost is where to reach a listen address from this machine.
func dialHost(addr string) (string, string) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", ""
	}
	if ip := net.ParseIP(h); h == "" || ip != nil && ip.IsUnspecified() {
		h = "127.0.0.1"
	}
	return h, p
}

func portOf(addr string) string {
	_, p, _ := net.SplitHostPort(addr)
	return p
}

func (c *Checker) answers(ctx context.Context) Result {
	r := Result{Name: "EdgeTAK answers"}
	addr := c.Cfg.EnrollAddr
	if addr == "" {
		addr = c.Cfg.HTTPSAddr
	}
	h, p := dialHost(addr)
	if p == "" {
		r.Status, r.Detail = Fail, "no HTTPS port is configured"
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{
		// Loopback: the certificate is for the public name, not 127.0.0.1.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort(h, p)+"/Marti/api/version", nil)
	res, err := client.Do(req)
	if err != nil {
		r.Status, r.Detail = Fail, fmt.Sprintf("nothing answers on port %s (%v)", p, shortErr(err))
		r.Fix = "is it running? sudo systemctl status edgetak; journalctl -u edgetak -n 50"
		return r
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 200))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		r.Status, r.Detail = Fail, fmt.Sprintf("port %s answered %s", p, res.Status)
		return r
	}
	r.Status, r.Detail = OK, fmt.Sprintf("%s on port %s", strings.TrimSpace(string(body)), p)
	return r
}

func (c *Checker) listening(ctx context.Context, ports []Port) []Result {
	var closed []string
	n := 0
	for _, p := range ports {
		if !p.Probe || p.UDP {
			continue
		}
		n++
		h, port := dialHost(p.Addr)
		d := net.Dialer{Timeout: 2 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(h, port))
		if err != nil {
			closed = append(closed, fmt.Sprintf("%s (%s)", port, p.Name))
			continue
		}
		conn.Close()
	}
	r := Result{Name: "Ports listening"}
	switch {
	case n == 0:
		r.Status, r.Detail = Skip, "no ports to check"
	case len(closed) > 0:
		r.Status, r.Detail = Fail, "not listening: "+strings.Join(closed, ", ")
		r.Fix = "see journalctl -u edgetak for why it couldn't listen (another program on the port?)"
	default:
		var list []string
		for _, p := range ports {
			if p.Probe && !p.UDP {
				list = append(list, portOf(p.Addr))
			}
		}
		r.Status, r.Detail = OK, strings.Join(list, ", ")
	}
	return []Result{r}
}

// spec is a port as firewalls write it: "8089/tcp".
func spec(p Port) string {
	proto := "tcp"
	if p.UDP {
		proto = "udp"
	}
	return portOf(p.Addr) + "/" + proto
}

func (c *Checker) firewall(ctx context.Context, ports []Port) Result {
	r := Result{Name: "Firewall"}
	if runtime.GOOS != "linux" {
		r.Status, r.Detail = Skip, "checked on Linux only"
		return r
	}
	if !c.Root() {
		r.Status, r.Detail = Skip, "run as root (sudo) to check ufw or firewalld"
		return r
	}
	var public []Port
	for _, p := range ports {
		// A port bound to loopback needs no opening.
		if h, _, _ := net.SplitHostPort(p.Addr); h != "" {
			if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() || h == "localhost" {
				continue
			}
		}
		public = append(public, p)
	}
	var open func(Port) bool
	var which, fix string
	if out, err := c.Command(ctx, "ufw", "status", "verbose"); err == nil && strings.Contains(out, "Status: active") {
		if strings.Contains(out, "allow (incoming)") {
			r.Status, r.Detail = OK, "ufw is active and allows all incoming connections"
			return r
		}
		rules := ufwRules(out)
		open = func(p Port) bool { return rules.allows(p) }
		which, fix = "ufw", "sudo ufw allow %s"
	} else if _, err := c.Command(ctx, "firewall-cmd", "--state"); err == nil {
		out, _ := c.Command(ctx, "firewall-cmd", "--list-ports")
		svc, _ := c.Command(ctx, "firewall-cmd", "--list-services")
		rules := firewalldRules(out, svc)
		open = func(p Port) bool { return rules.allows(p) }
		which, fix = "firewalld", "sudo firewall-cmd --permanent --add-port=%s && sudo firewall-cmd --reload"
	} else {
		r.Status, r.Detail = OK, "no active ufw or firewalld (check your router or cloud firewall too)"
		return r
	}
	var shut []string
	for _, p := range public {
		if !open(p) {
			shut = append(shut, spec(p))
		}
	}
	if len(shut) > 0 {
		r.Status, r.Detail = Warn, fmt.Sprintf("%s is active and doesn't allow %s", which, strings.Join(shut, ", "))
		var fixes []string
		for _, s := range shut {
			fixes = append(fixes, fmt.Sprintf(fix, s))
		}
		r.Fix = strings.Join(fixes, "; ")
		return r
	}
	r.Status, r.Detail = OK, which+" allows all of EdgeTAK's ports"
	return r
}

// portRules are allowed port ranges by protocol ("" = both).
type portRules []struct {
	lo, hi int
	proto  string
}

func (rs portRules) allows(p Port) bool {
	n, _ := strconv.Atoi(portOf(p.Addr))
	proto := "tcp"
	if p.UDP {
		proto = "udp"
	}
	for _, r := range rs {
		if n >= r.lo && n <= r.hi && (r.proto == "" || r.proto == proto) {
			return true
		}
	}
	return false
}

// addRule parses "8089", "8089/tcp" or "8000:8100/udp" (ufw) or
// "8000-8100/tcp" (firewalld).
func (rs *portRules) addRule(s string) {
	ports, proto, _ := strings.Cut(s, "/")
	lo, hi, ok := strings.Cut(ports, ":")
	if !ok {
		lo, hi, ok = strings.Cut(ports, "-")
	}
	if !ok {
		hi = lo
	}
	// "80,443/tcp" lists several.
	if strings.Contains(lo, ",") {
		for _, one := range strings.Split(ports, ",") {
			rs.addRule(one + "/" + proto)
		}
		return
	}
	a, err1 := strconv.Atoi(lo)
	b, err2 := strconv.Atoi(hi)
	if err1 != nil || err2 != nil {
		return
	}
	*rs = append(*rs, struct {
		lo, hi int
		proto  string
	}{a, b, proto})
}

// ufwRules reads the ALLOW rules from "ufw status verbose".
func ufwRules(out string) portRules {
	var rs portRules
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !slices.Contains(f[1:], "ALLOW") || slices.Contains(f[1:], "OUT") {
			continue
		}
		switch f[0] {
		case "Anywhere":
			rs.addRule("1:65535")
		default:
			rs.addRule(f[0])
		}
	}
	return rs
}

// firewalldServices are the services whose ports EdgeTAK may need.
var firewalldServices = map[string]string{"http": "80/tcp", "https": "443/tcp"}

func firewalldRules(ports, services string) portRules {
	var rs portRules
	for _, p := range strings.Fields(ports) {
		rs.addRule(p)
	}
	for _, s := range strings.Fields(services) {
		if p, ok := firewalldServices[s]; ok {
			rs.addRule(p)
		}
	}
	return rs
}

func localAddrs() []net.IP {
	var out []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n.IP)
		}
	}
	return out
}

func (c *Checker) isLocal(ip net.IP) bool {
	return ip.IsLoopback() || slices.ContainsFunc(c.LocalAddrs(), ip.Equal)
}

func (c *Checker) address(ctx context.Context) Result {
	r := Result{Name: "Public address"}
	host := c.Cfg.PublicHost
	forward := "devices on the internet reach it only if your router or cloud firewall forwards EdgeTAK's ports to this machine"
	if host == "" {
		r.Status, r.Detail = Warn, "public_host isn't set: connection packages and QR codes use the first address EdgeTAK finds"
		r.Fix = "set it: rerun the installer with --public-host NAME, or edit public_host in the config and restart"
		return r
	}
	if ip := net.ParseIP(host); ip != nil {
		switch {
		case c.isLocal(ip):
			r.Status, r.Detail = OK, host+" is an address of this machine"
		case ip.IsPrivate():
			r.Status, r.Detail = Warn, host+" is a private address, but not one of this machine's"
			r.Fix = "set public_host to an address devices can reach this server on"
		default:
			r.Status, r.Detail = OK, host+" isn't on this machine; "+forward
		}
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := c.LookupHost(ctx, host)
	if err != nil || len(addrs) == 0 {
		r.Status, r.Detail = Fail, fmt.Sprintf("%s doesn't resolve (%v)", host, shortErr(err))
		r.Fix = "create a DNS A record for " + host + " pointing to this server's public address"
		return r
	}
	var local, private bool
	for _, a := range addrs {
		if ip := net.ParseIP(a); ip != nil {
			local = local || c.isLocal(ip)
			private = private || ip.IsPrivate()
		}
	}
	list := strings.Join(addrs, ", ")
	switch {
	case local:
		r.Status, r.Detail = OK, fmt.Sprintf("%s resolves to %s, this machine", host, list)
	case private:
		r.Status, r.Detail = Warn, fmt.Sprintf("%s resolves to %s, a private address that isn't this machine's", host, list)
		r.Fix = "point " + host + " to this server"
	default:
		r.Status, r.Detail = OK, fmt.Sprintf("%s resolves to %s; %s", host, list, forward)
	}
	return r
}

func (c *Checker) certificate(ctx context.Context) Result {
	r := Result{Name: "Certificate"}
	addr := c.Cfg.EnrollAddr
	if addr == "" {
		addr = c.Cfg.HTTPSAddr
	}
	h, p := dialHost(addr)
	if p == "" {
		r.Status, r.Detail = Skip, "no HTTPS port"
		return r
	}
	host := c.Cfg.PublicHost
	conf := &tls.Config{InsecureSkipVerify: true}
	if host != "" && net.ParseIP(host) == nil {
		conf.ServerName = host
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 4 * time.Second}, Config: conf}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(h, p))
	if err != nil {
		r.Status, r.Detail = Skip, fmt.Sprintf("couldn't connect to port %s (%v)", p, shortErr(err))
		return r
	}
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	conn.Close()
	if len(certs) == 0 {
		r.Status, r.Detail = Fail, "port "+p+" sent no certificate"
		return r
	}
	leaf := certs[0]
	left := time.Until(leaf.NotAfter)
	days := int(left.Hours() / 24)
	if left <= 0 {
		r.Status, r.Detail = Fail, fmt.Sprintf("port %s's certificate expired on %s", p, leaf.NotAfter.Format("2006-01-02"))
		r.Fix = "restart EdgeTAK to renew it; for Let's Encrypt, port 80 must be reachable from the internet"
		return r
	}
	le := c.Cfg.PublicCert.Mode == "letsencrypt"
	if le {
		inter := x509.NewCertPool()
		for _, ic := range certs[1:] {
			inter.AddCert(ic)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: c.Roots, Intermediates: inter, DNSName: host}); err != nil {
			r.Status, r.Detail = Warn, fmt.Sprintf("Let's Encrypt is on, but port %s still has a certificate devices won't trust (%s)", p, shortErr(err))
			r.Fix = "if it was just installed, wait a minute and check again (journalctl -u edgetak | grep \"Let's Encrypt\"); port 80 must be reachable from the internet"
			return r
		}
	}
	if host != "" {
		if err := leaf.VerifyHostname(host); err != nil {
			r.Status, r.Detail = Warn, fmt.Sprintf("port %s's certificate isn't for %s; devices may refuse it", p, host)
			r.Fix = "restart EdgeTAK after changing public_host so it makes a new server certificate"
			return r
		}
	}
	kind := "EdgeTAK's own"
	if le {
		kind = "a publicly trusted"
	}
	r.Status, r.Detail = OK, fmt.Sprintf("%s certificate on port %s, valid for %d more days", kind, p, days)
	if days < 14 {
		r.Status = Warn
		r.Fix = "it should renew by itself; if it doesn't, see journalctl -u edgetak"
	}
	return r
}

func (c *Checker) clock(ctx context.Context) Result {
	r := Result{Name: "Clock"}
	out, err := c.Command(ctx, "timedatectl", "show", "-p", "NTPSynchronized", "--value")
	switch strings.TrimSpace(out) {
	case "yes":
		r.Status, r.Detail = OK, "synchronized (NTP)"
	case "no":
		r.Status, r.Detail = Warn, "not NTP-synchronized; a wrong date makes certificates look invalid to devices"
		r.Fix = "sudo timedatectl set-ntp true (a Raspberry Pi has no battery-backed clock)"
	default:
		_ = err
		r.Status, r.Detail = Skip, "timedatectl isn't available here"
	}
	return r
}

func (c *Checker) disk() Result {
	r := Result{Name: "Disk space"}
	free, err := c.FreeBytes(c.DataDir)
	if errors.Is(err, errors.ErrUnsupported) {
		r.Status, r.Detail = Skip, "not checked on this system"
		return r
	}
	if err != nil {
		r.Status, r.Detail = Skip, shortErr(err)
		return r
	}
	gb := float64(free) / (1 << 30)
	r.Detail = fmt.Sprintf("%.1f GB free for %s", gb, c.DataDir)
	switch {
	case free < 200<<20:
		r.Status, r.Fix = Fail, "free some space: data packages, recordings and history need room"
	case free < 1<<30:
		r.Status, r.Fix = Warn, "less than 1 GB left; set data retention in the console (Server → Data retention)"
	default:
		r.Status = OK
	}
	return r
}

func (c *Checker) initialPassword() Result {
	r := Result{Name: "Initial password"}
	f := filepath.Join(c.DataDir, "initial-admin-password.txt")
	if _, err := os.Stat(f); err == nil {
		r.Status, r.Detail = Warn, f+" is still there"
		r.Fix = "change the admin password in the console, then delete the file"
		return r
	}
	r.Status, r.Detail = OK, "the generated password file is gone"
	return r
}

// shortErr is an error without Go's "dial tcp 127.0.0.1:8446:" prefixes.
func shortErr(err error) string {
	if err == nil {
		return "no addresses"
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return s
}
