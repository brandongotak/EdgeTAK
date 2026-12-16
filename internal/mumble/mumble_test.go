package mumble

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestConfigure(t *testing.T) {
	m := &Manager{Dir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	err := m.Configure(Config{Port: 64738, Name: `Ops "A"`, Welcome: "hi\nthere", MaxUsers: 50, Bandwidth: 72000,
		IcePort: 6502, IceSecret: "ice", Password: "hidden", AuthURL: "http://127.0.0.1:1/auth", Secret: "s",
		CertFile: "/c.pem", KeyFile: "/k.pem"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.path("mumble-server.ini"))
	ini := string(b)
	for _, want := range []string{
		`ice="tcp -h 127.0.0.1 -p 6502"`, `icesecretwrite="ice"`, `serverpassword="hidden"`, "port=64738", "users=50",
		`registerName="Ops \"A\""`, `welcometext="hi there"`, "sslCert=/c.pem", "database=" + m.path("mumble-server.sqlite"),
	} {
		if !strings.Contains(ini, want+"\n") {
			t.Errorf("ini lacks %s:\n%s", want, ini)
		}
	}
	var link map[string]string
	b, _ = os.ReadFile(m.path("link.json"))
	if err := json.Unmarshal(b, &link); err != nil || link["ice"] != "tcp -h 127.0.0.1 -p 6502" || link["state_file"] != m.path("state.json") {
		t.Errorf("link.json: %s", b)
	}
	if b, _ := os.ReadFile(m.path("edgetak_mumble.py")); !strings.Contains(string(b), "class Authenticator") {
		t.Error("the link program isn't written")
	}
}

func TestWriteStateOnlyOnChange(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	st := State{Users: map[string]User{"a": {ID: 1000, Groups: []string{"tak_b", "tak_a"}}}, Channels: []Channel{{Group: "tak_b", Name: "b"}, {Group: "tak_a", Name: "a"}}}
	if err := m.WriteState(st); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(m.path("state.json"))
	if !strings.Contains(string(b), `"groups":["tak_a","tak_b"]`) || strings.Index(string(b), `"tak_a","name"`) > strings.Index(string(b), `"tak_b","name"`) {
		t.Errorf("not sorted: %s", b)
	}
	os.Remove(m.path("state.json"))
	m.WriteState(st)
	if _, err := os.Stat(m.path("state.json")); err == nil {
		t.Error("written again though nothing changed")
	}
}
