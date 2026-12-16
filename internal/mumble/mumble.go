// Package mumble runs a Mumble voice server for EdgeTAK's users as child
// processes of EdgeTAK, with a configuration EdgeTAK writes.
//
// The Mumble server (mumble-server, once called Murmur) is installed from
// the system's packages (the admin console asks a root helper to do it),
// but EdgeTAK runs it from its own data directory as its own user, so the
// console can change its settings and restart it without root. A small
// Python program EdgeTAK writes (scripts/edgetak_mumble.py) links the two
// over Mumble's Ice interface, on this machine only: Mumble asks it to
// check each sign-in, and it asks EdgeTAK; it keeps a channel for each
// EdgeTAK group that only the group's members may enter; and it reports who
// is connected. EdgeTAK and that program exchange state through files in
// the data directory: state.json (users, groups, channels) one way,
// status.json back.
package mumble

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed scripts/edgetak_mumble.py
var linkScript []byte

const logLines = 300

// Config is what EdgeTAK's settings make of the Mumble server's.
type Config struct {
	Port      int    // TCP and UDP (64738)
	Name      string // the top channel's name
	Welcome   string // shown when someone connects (HTML)
	MaxUsers  int
	Bandwidth int // bits per second per user
	IcePort   int // 127.0.0.1 only
	IceSecret string
	// Password is the server password, which only guests need: the users
	// EdgeTAK signs in are registered users to Mumble, which don't. Nobody
	// knows it, so without EdgeTAK's sign-in (before the link is up, or if
	// it fails) nobody gets in. Empty when guests are let in.
	Password string
	AuthURL  string
	Secret   string
	CertFile string
	KeyFile  string
}

// State is what the link program needs to know about EdgeTAK's users.
type State struct {
	Users    map[string]User `json:"users"` // Mumble name -> user
	Channels []Channel       `json:"channels"`
}

// User is an EdgeTAK user as Mumble knows them.
type User struct {
	ID     int      `json:"id"`     // Mumble's user ID (stable)
	Groups []string `json:"groups"` // Mumble group names
	Admin  bool     `json:"admin,omitempty"`
}

// Channel is a channel kept for an EdgeTAK group.
type Channel struct {
	Group string `json:"group"` // the Mumble group allowed in
	Name  string `json:"name"`
}

// Connected is someone connected, as the link program reports them.
type Connected struct {
	Name    string `json:"name"`
	Channel string `json:"channel"`
	Online  int    `json:"online"` // seconds
	Idle    int    `json:"idle"`
	Address string `json:"address"`
	Muted   bool   `json:"muted"`
	Deaf    bool   `json:"deaf"`
	Guest   bool   `json:"guest,omitempty"`
	Client  string `json:"client"`
	OS      string `json:"os"`
}

// ChannelStatus is a channel and how many are in it.
type ChannelStatus struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Parent int    `json:"parent"`
	Users  int    `json:"users"`
}

// Status is what the admin console shows.
type Status struct {
	Installed bool            `json:"installed"`
	Binary    string          `json:"binary,omitempty"`
	Python    bool            `json:"python"` // python3 with Ice, for the link
	Running   bool            `json:"running"`
	Linked    bool            `json:"linked"`
	Version   string          `json:"version,omitempty"`
	Started   time.Time       `json:"started,omitzero"`
	Restarts  int             `json:"restarts"`
	LastExit  string          `json:"last_exit,omitempty"`
	Users     []Connected     `json:"users"`
	Channels  []ChannelStatus `json:"channels"`
	Log       []string        `json:"log"`
}

// Manager supervises the Mumble server and the link program.
type Manager struct {
	Dir    string // <data>/mumble
	Binary string // mumble-server executable; "" = look for it
	Python string // python3; "" = /usr/bin/python3
	Log    *slog.Logger

	mu         sync.Mutex
	enabled    bool
	server     *child
	link       *child
	lines      []string
	lastState  []byte
	iceOK      bool
	iceChecked time.Time
	wake       chan struct{} // closed (and replaced) to wake the supervisors
}

// FindBinary returns the Mumble server executable, if installed.
func (m *Manager) FindBinary() string {
	if m.Binary != "" {
		if _, err := os.Stat(m.Binary); err == nil {
			return m.Binary
		}
		return ""
	}
	for _, p := range []string{"/usr/bin/mumble-server", "/usr/sbin/murmurd", "/usr/bin/murmurd", "/usr/local/bin/mumble-server"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, n := range []string{"mumble-server", "murmurd"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func (m *Manager) python() string {
	if m.Python != "" {
		return m.Python
	}
	return "/usr/bin/python3"
}

// HasIce reports whether python3 has a working Ice (python3-zeroc-ice) and
// its slice files (zeroc-ice-slice), which the link program needs. (Ubuntu
// 22.04's python3-zeroc-ice can't be imported.) The answer is kept for a
// minute.
func (m *Manager) HasIce() bool {
	m.mu.Lock()
	if time.Since(m.iceChecked) < time.Minute {
		ok := m.iceOK
		m.mu.Unlock()
		return ok
	}
	m.mu.Unlock()
	ok := false
	if _, err := os.Stat(m.python()); err == nil {
		for _, p := range []string{"/usr/share/ice/slice/Ice/SliceChecksumDict.ice", "/usr/share/slice/Ice/SliceChecksumDict.ice"} {
			if _, err := os.Stat(p); err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				ok = exec.CommandContext(ctx, m.python(), "-I", "-c", "import Ice").Run() == nil
				cancel()
				break
			}
		}
	}
	m.mu.Lock()
	m.iceOK, m.iceChecked = ok, time.Now()
	m.mu.Unlock()
	return ok
}

func (m *Manager) path(name string) string { return filepath.Join(m.Dir, name) }

// FreeIcePort picks a free local port for Mumble's Ice interface.
func FreeIcePort() int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 6502
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// Configure writes the Mumble server's configuration and the link
// program. Restart applies them.
func (m *Manager) Configure(c Config) error {
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return err
	}
	if err := writeAtomic(m.path("edgetak_mumble.py"), linkScript, 0o640); err != nil {
		return err
	}
	ice := fmt.Sprintf("tcp -h 127.0.0.1 -p %d", c.IcePort)
	link, _ := json.MarshalIndent(map[string]string{
		"ice": ice, "ice_secret": c.IceSecret, "auth_url": c.AuthURL, "secret": c.Secret,
		"state_file": m.path("state.json"), "status_file": m.path("status.json"), "managed_file": m.path("channels.json"),
	}, "", " ")
	if err := writeAtomic(m.path("link.json"), link, 0o600); err != nil {
		return err
	}
	return writeAtomic(m.path("mumble-server.ini"), []byte(m.config(c, ice)), 0o600)
}

// ini quotes a value for the Mumble server's ini file.
func ini(s string) string {
	s = strings.NewReplacer("\r", "", "\n", " ", `\`, `\\`, `"`, `\"`).Replace(s)
	return `"` + s + `"`
}

func (m *Manager) config(c Config, ice string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("; Written by EdgeTAK, which overwrites it: change these settings in the")
	w("; admin console (Messages -> Mumble voice), not here.")
	w("database=%s", m.path("mumble-server.sqlite"))
	w("ice=%s", ini(ice))
	w("icesecretread=%s", ini(c.IceSecret))
	w("icesecretwrite=%s", ini(c.IceSecret))
	w("logfile=")
	w("logdays=-1") // its own log table: EdgeTAK keeps the log
	w("pidfile=%s", m.path("mumble-server.pid"))
	w("host=")
	w("port=%d", c.Port)
	w("users=%d", c.MaxUsers)
	w("bandwidth=%d", c.Bandwidth)
	w("welcometext=%s", ini(c.Welcome))
	w("registerName=%s", ini(c.Name))
	w("serverpassword=%s", ini(c.Password))
	w("allowhtml=true")
	w("rememberchannel=true")
	w("certrequired=false")
	w("sendversion=true")
	w("bonjour=false")
	w("allowping=true")
	w("autobanAttempts=10")
	w("autobanTimeframe=120")
	w("autobanTime=300")
	// EdgeTAK user names, as they are.
	w(`username=".+"`)
	w(`channelname=".+"`)
	w("sslCert=%s", c.CertFile)
	w("sslKey=%s", c.KeyFile)
	w("")
	w("[Ice]")
	w("Ice.Warn.UnknownProperties=1")
	w("Ice.MessageSizeMax=65536")
	return b.String()
}

// WriteState gives the link program EdgeTAK's users and channels (only
// when they changed: it re-reads the file every few seconds).
func (m *Manager) WriteState(st State) error {
	for name, u := range st.Users {
		sort.Strings(u.Groups)
		st.Users[name] = u
	}
	sort.Slice(st.Channels, func(i, j int) bool { return st.Channels[i].Group < st.Channels[j].Group })
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	m.mu.Lock()
	same := bytes.Equal(b, m.lastState)
	m.mu.Unlock()
	if same {
		return nil
	}
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return err
	}
	if err := writeAtomic(m.path("state.json"), b, 0o640); err != nil {
		return err
	}
	m.mu.Lock()
	m.lastState = b
	m.mu.Unlock()
	return nil
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---- process supervision ----

// child is one supervised process.
type child struct {
	name       string
	mu         sync.Mutex
	cmd        *exec.Cmd
	exited     chan struct{}
	started    time.Time
	lastExit   string
	restarts   int
	restarting bool
}

func (m *Manager) init() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server == nil {
		m.server = &child{name: "Mumble server"}
		m.link = &child{name: "link"}
	}
	if m.wake == nil {
		m.wake = make(chan struct{})
	}
}

func (m *Manager) woken() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.wake
}

// SetEnabled starts or stops the Mumble server.
func (m *Manager) SetEnabled(on bool) {
	m.init()
	m.mu.Lock()
	was := m.enabled
	m.enabled = on
	m.mu.Unlock()
	if was && !on {
		m.stop(m.link)
		m.stop(m.server)
	}
	m.kick()
}

func (m *Manager) isEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled
}

// Run keeps the Mumble server and the link running while enabled, until
// ctx is done.
func (m *Manager) Run(ctx context.Context) {
	m.init()
	go m.supervise(ctx, m.link, func() (*exec.Cmd, error) {
		if !m.HasIce() {
			return nil, fmt.Errorf("python3 with Ice is missing (python3-zeroc-ice, zeroc-ice-slice)")
		}
		os.Remove(m.path("status.json")) // stale until the link writes it
		return exec.Command(m.python(), "-I", m.path("edgetak_mumble.py"), m.path("link.json")), nil
	})
	m.supervise(ctx, m.server, func() (*exec.Cmd, error) {
		bin := m.FindBinary()
		if bin == "" {
			return nil, nil
		}
		stopLeftover(m.path("mumble-server.pid"), m.path("mumble-server.ini"))
		return exec.Command(bin, "-fg", "-ini", m.path("mumble-server.ini")), nil
	})
}

func (m *Manager) supervise(ctx context.Context, c *child, command func() (*exec.Cmd, error)) {
	backoff := time.Second
	for ctx.Err() == nil {
		var cmd *exec.Cmd
		var err error
		wake := m.woken()
		if m.isEnabled() {
			cmd, err = command()
		}
		if cmd == nil {
			if err != nil {
				m.note(c.name + ": " + err.Error())
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-time.After(30 * time.Second): // installed meanwhile?
			}
			continue
		}
		began := time.Now()
		if err := m.start(c, cmd); err != nil {
			m.note("can't start the " + c.name + ": " + err.Error())
			m.Log.Error("Mumble failed to start", "process", c.name, "err", err)
		} else {
			c.mu.Lock()
			exited := c.exited
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				m.stop(c)
				return
			case <-exited:
			}
		}
		if time.Since(began) > time.Minute {
			backoff = time.Second
		}
		if m.isEnabled() {
			c.mu.Lock()
			c.restarts++
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}

func (m *Manager) start(c *child, cmd *exec.Cmd) error {
	cmd.Dir = m.Dir
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	c.mu.Lock()
	c.cmd, c.exited, c.started = cmd, exited, time.Now()
	c.mu.Unlock()
	m.Log.Info("Mumble started", "process", c.name, "pid", cmd.Process.Pid)
	prefix := ""
	if c == m.link {
		prefix = "EdgeTAK: "
	}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			m.note(prefix + sc.Text())
		}
		err := cmd.Wait()
		msg := "exited"
		if err != nil {
			msg = err.Error()
		}
		c.mu.Lock()
		c.cmd = nil
		expected := !m.isEnabled() || c.restarting
		c.restarting = false
		if !expected {
			c.lastExit = time.Now().Format(time.RFC3339) + ": " + msg
		}
		c.mu.Unlock()
		if !expected {
			m.Log.Warn("Mumble stopped; restarting", "process", c.name, "err", msg)
			m.note(c.name + " stopped: " + msg)
		}
		close(exited)
	}()
	return nil
}

func (m *Manager) note(line string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lines = append(m.lines, line)
	if len(m.lines) > logLines {
		m.lines = m.lines[len(m.lines)-logLines:]
	}
}

func (m *Manager) stop(c *child) {
	c.mu.Lock()
	cmd, exited := c.cmd, c.exited
	c.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	interrupt(cmd.Process)
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		<-exited
	}
}

func (m *Manager) kick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	close(m.wake)
	m.wake = make(chan struct{})
}

// Remove stops the Mumble server and deletes everything EdgeTAK keeps for
// it (its configuration, database and the link), except keep (the
// installer helper's request file).
func (m *Manager) Remove(keep ...string) error {
	m.SetEnabled(false)
	m.mu.Lock()
	m.lastState, m.lines, m.iceChecked = nil, nil, time.Time{}
	m.mu.Unlock()
	for _, c := range []*child{m.server, m.link} {
		c.mu.Lock()
		c.restarts, c.lastExit = 0, ""
		c.mu.Unlock()
	}
	entries, err := os.ReadDir(m.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !slices.Contains(keep, e.Name()) {
			errs = append(errs, os.RemoveAll(m.path(e.Name())))
		}
	}
	return errors.Join(errs...)
}

// Restart stops both processes; Run starts them again with the current
// files.
func (m *Manager) Restart() {
	m.init()
	for _, c := range []*child{m.link, m.server} {
		c.mu.Lock()
		c.restarting = c.cmd != nil
		c.mu.Unlock()
		m.stop(c)
	}
	m.kick()
}

// Status reports the processes and what the link last wrote.
func (m *Manager) Status() Status {
	m.init()
	st := Status{Users: []Connected{}, Channels: []ChannelStatus{}}
	st.Binary = m.FindBinary()
	st.Installed = st.Binary != ""
	st.Python = m.HasIce()
	m.server.mu.Lock()
	st.Running = m.server.cmd != nil
	if st.Running {
		st.Started = m.server.started
	}
	st.Restarts, st.LastExit = m.server.restarts, m.server.lastExit
	m.server.mu.Unlock()
	m.link.mu.Lock()
	linkRunning := m.link.cmd != nil
	if m.link.lastExit != "" && st.LastExit == "" {
		st.LastExit = m.link.lastExit
	}
	m.link.mu.Unlock()
	m.mu.Lock()
	st.Log = append([]string{}, m.lines...)
	m.mu.Unlock()
	if !st.Running || !linkRunning {
		return st
	}
	var ps struct {
		Version  string          `json:"version"`
		Users    []Connected     `json:"users"`
		Channels []ChannelStatus `json:"channels"`
	}
	if b, err := os.ReadFile(m.path("status.json")); err == nil && json.Unmarshal(b, &ps) == nil {
		st.Linked = true
		st.Version = ps.Version
		if ps.Users != nil {
			st.Users = ps.Users
		}
		if ps.Channels != nil {
			st.Channels = ps.Channels
		}
		sort.Slice(st.Users, func(i, j int) bool { return st.Users[i].Name < st.Users[j].Name })
	}
	return st
}
