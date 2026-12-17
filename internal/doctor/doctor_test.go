package doctor

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/config"
)

func TestPorts(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	c := &Checker{Cfg: cfg, DataDir: dir}
	names := func() string {
		var s []string
		for _, p := range c.Ports() {
			s = append(s, spec(p))
		}
		return strings.Join(s, " ")
	}
	if got := names(); got != "8087/tcp 8089/tcp 8443/tcp 8446/tcp 8080/tcp" {
		t.Fatalf("default ports: %s", got)
	}
	// Plain TCP turned off in the console, UDP input and federation on.
	os.WriteFile(filepath.Join(dir, "db.json"), []byte(`{"plain_tcp_off":true,"udp_input":{"enabled":true},"federation":{"listen_enabled":true,"listen_port":9100}}`), 0o600)
	if got := names(); got != "8089/tcp 8443/tcp 8446/tcp 8080/tcp 8087/udp 9100/tcp" {
		t.Fatalf("with db settings: %s", got)
	}
	c.Cfg.PublicCert.Mode = "letsencrypt"
	if got := names(); !strings.Contains(got, "80/tcp") {
		t.Fatalf("Let's Encrypt needs port 80: %s", got)
	}
}

func TestFirewallRules(t *testing.T) {
	ufw := `Status: active
Logging: on (low)
Default: deny (incoming), allow (outgoing), disabled (routed)
New profiles: skip

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW IN    Anywhere
8089/tcp                   ALLOW IN    Anywhere                   # EdgeTAK
8443:8446/tcp              ALLOW IN    Anywhere
8087                       ALLOW IN    10.0.0.0/8
9001/tcp                   DENY IN     Anywhere
8089/tcp (v6)              ALLOW IN    Anywhere (v6)
`
	rs := ufwRules(ufw)
	for addr, want := range map[string]bool{":8089": true, ":8443": true, ":8446": true, ":8444": true, ":8087": true, ":9001": false, ":8080": false} {
		if got := rs.allows(Port{Addr: addr}); got != want {
			t.Errorf("ufw %s/tcp: %v, want %v", addr, got, want)
		}
	}
	if !rs.allows(Port{Addr: ":8087", UDP: true}) || rs.allows(Port{Addr: ":8089", UDP: true}) {
		t.Error("ufw protocols")
	}
	fw := firewalldRules("8089/tcp 8443-8446/tcp 8087/udp\n", "ssh http\n")
	for _, p := range []Port{{Addr: ":8089"}, {Addr: ":8445"}, {Addr: ":80"}, {Addr: ":8087", UDP: true}} {
		if !fw.allows(p) {
			t.Errorf("firewalld should allow %s", spec(p))
		}
	}
	if fw.allows(Port{Addr: ":8087"}) || fw.allows(Port{Addr: ":443"}) {
		t.Error("firewalld allows too much")
	}
}

func TestFirewallCheck(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the firewall check runs on Linux")
	}
	ports := []Port{{Name: "a", Addr: ":8089"}, {Name: "b", Addr: ":8080"}, {Name: "loop", Addr: "127.0.0.1:8098"}}
	c := &Checker{Root: func() bool { return true }, Command: func(_ context.Context, name string, _ ...string) (string, error) {
		if name == "ufw" {
			return "Status: active\nDefault: deny (incoming)\n8089/tcp ALLOW IN Anywhere\n", nil
		}
		return "", errors.New("not found")
	}}
	r := c.firewall(context.Background(), ports)
	if r.Status != Warn || !strings.Contains(r.Detail, "8080/tcp") || strings.Contains(r.Detail, "8098") || !strings.Contains(r.Fix, "sudo ufw allow 8080/tcp") {
		t.Fatalf("ufw missing a port: %+v", r)
	}
	c.Root = func() bool { return false }
	if r := c.firewall(context.Background(), ports); r.Status != Skip {
		t.Fatalf("not root: %+v", r)
	}
}

func TestAddress(t *testing.T) {
	c := &Checker{
		LocalAddrs: func() []net.IP { return []net.IP{net.ParseIP("192.168.1.5")} },
		LookupHost: func(_ context.Context, h string) ([]string, error) {
			switch h {
			case "here.example":
				return []string{"192.168.1.5"}, nil
			case "public.example":
				return []string{"203.0.113.7"}, nil
			case "other.example":
				return []string{"10.9.9.9"}, nil
			}
			return nil, errors.New("no such host")
		},
	}
	for host, want := range map[string]string{
		"": Warn, "192.168.1.5": OK, "192.168.1.99": Warn, "203.0.113.7": OK,
		"here.example": OK, "public.example": OK, "other.example": Warn, "missing.example": Fail,
	} {
		c.Cfg.PublicHost = host
		if r := c.address(context.Background()); r.Status != want {
			t.Errorf("%q: %+v, want %s", host, r, want)
		}
	}
}

func TestDiskAndPassword(t *testing.T) {
	dir := t.TempDir()
	c := &Checker{DataDir: dir, FreeBytes: func(string) (uint64, error) { return 100 << 20, nil }}
	if r := c.disk(); r.Status != Fail {
		t.Fatalf("100 MB free: %+v", r)
	}
	c.FreeBytes = func(string) (uint64, error) { return 5 << 30, nil }
	if r := c.disk(); r.Status != OK {
		t.Fatalf("5 GB free: %+v", r)
	}
	if r := c.initialPassword(); r.Status != OK {
		t.Fatal(r)
	}
	os.WriteFile(filepath.Join(dir, "initial-admin-password.txt"), []byte("x"), 0o600)
	if r := c.initialPassword(); r.Status != Warn {
		t.Fatal(r)
	}
}

func TestListeningAndAnswers(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	freeAddr := free.Addr().String()
	free.Close()
	c := &Checker{}
	rs := c.listening(context.Background(), []Port{{Name: "up", Addr: ln.Addr().String(), Probe: true}, {Name: "down", Addr: freeAddr, Probe: true}})
	if rs[0].Status != Fail || !strings.Contains(rs[0].Detail, "(down)") || strings.Contains(rs[0].Detail, "(up)") {
		t.Fatalf("%+v", rs[0])
	}
	c.Cfg.EnrollAddr = freeAddr
	if r := c.answers(context.Background()); r.Status != Fail {
		t.Fatalf("nothing on the port: %+v", r)
	}
	if !Failed(rs) || Failed([]Result{{Status: Warn}}) {
		t.Fatal("Failed")
	}
}
