package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/mumble"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

func TestMumbleGroup(t *testing.T) {
	for in, want := range map[string]string{
		"Cyan":     "tak_Cyan",
		"team-1.a": "tak_team-1.a",
	} {
		if got := mumbleGroup(in); got != want {
			t.Errorf("mumbleGroup(%q) = %q, want %q", in, got, want)
		}
	}
	// Names Mumble would read differently get a hash, so they don't clash.
	a, b := mumbleGroup("Red Team"), mumbleGroup("Red_Team")
	if !strings.HasPrefix(a, "tak_Red_Team_") || a == b || b != "tak_Red_Team" {
		t.Errorf("Red Team = %q, Red_Team = %q", a, b)
	}
}

func mumbleServer(t *testing.T) *Server {
	t.Helper()
	s := guardServer(t)
	s.Cfg.AnonymousGroup = "__ANON__"
	s.Mumble = &mumble.Manager{Dir: t.TempDir(), Log: s.Log}
	for _, g := range []string{"Cyan", "Red Team"} {
		if _, err := s.Store.CreateGroup(g, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Store.CreateUser("Bob", "bob-password-1", []string{"Red Team"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateUser("alice", func(u *store.User) error { u.Groups = []string{"Cyan"}; return nil }); err != nil {
		t.Fatal(err)
	}
	s.Store.UpdateMumble(func(x *store.MumbleSettings) error { x.Secret, x.Enabled = "link-secret", true; return nil })
	return s
}

func TestMumbleSync(t *testing.T) {
	s := mumbleServer(t)
	s.mumbleSync()
	read := func() mumble.State {
		b, err := os.ReadFile(filepath.Join(s.Mumble.Dir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		var st mumble.State
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	st := read()
	alice, bob := st.Users["alice"], st.Users["Bob"]
	if alice.ID < mumbleFirstUserID || bob.ID < mumbleFirstUserID || alice.ID == bob.ID {
		t.Fatalf("IDs: alice %d, Bob %d", alice.ID, bob.ID)
	}
	if !slices.Equal(alice.Groups, []string{"tak_Cyan"}) || alice.Admin || !bob.Admin || !slices.Equal(bob.Groups, []string{mumbleGroup("Red Team")}) {
		t.Errorf("users: %+v", st.Users)
	}
	if len(st.Channels) != 2 {
		t.Errorf("channels: %+v", st.Channels)
	}

	// IDs stay; a new user gets a new one; a disabled user is left out.
	s.Store.CreateUser("carol", "carol-password-1", nil, false)
	s.Store.UpdateUser("Bob", func(u *store.User) error { u.Disabled = true; return nil })
	s.mumbleSync()
	st = read()
	if st.Users["alice"].ID != alice.ID {
		t.Errorf("alice's ID changed: %d -> %d", alice.ID, st.Users["alice"].ID)
	}
	if c := st.Users["carol"]; c.ID <= max(alice.ID, bob.ID) {
		t.Errorf("carol's ID %d", c.ID)
	}
	if _, ok := st.Users["Bob"]; ok {
		t.Error("a disabled user is still in the list")
	}

	// No group channels.
	s.Store.UpdateMumble(func(x *store.MumbleSettings) error { x.NoGroupChannels = true; return nil })
	s.mumbleSync()
	if st = read(); len(st.Channels) != 0 {
		t.Errorf("channels with group channels off: %+v", st.Channels)
	}
}

func TestMumbleAuth(t *testing.T) {
	s := mumbleServer(t)
	ask := func(secret, body string) (int, map[string]any) {
		r := httptest.NewRequest("POST", "/auth", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:50000"
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		s.mumbleAuth(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := ask("link-secret", `{"username":"alice","password":"right-password-1"}`)
	if code != http.StatusOK || out["name"] != "alice" || out["id"].(float64) < mumbleFirstUserID {
		t.Fatalf("alice: %d %v", code, out)
	}
	if gs := out["groups"].([]any); len(gs) != 1 || gs[0] != "tak_Cyan" {
		t.Errorf("alice's groups: %v", gs)
	}
	// Names as typed in another case find the user; admins join "admin".
	code, out = ask("link-secret", `{"username":"bob","password":"bob-password-1"}`)
	if code != http.StatusOK || out["name"] != "Bob" || !slices.Contains(out["groups"].([]any), any("admin")) {
		t.Errorf("bob: %d %v", code, out)
	}
	if code, _ := ask("link-secret", `{"username":"alice","password":"wrong"}`); code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", code)
	}
	if code, _ := ask("link-secret", `{"username":"nobody","password":"x"}`); code != http.StatusUnauthorized {
		t.Errorf("no such user: %d", code)
	}
	if code, _ := ask("link-secret", `{"username":"alice","password":"","cert":"not a certificate"}`); code != http.StatusUnauthorized {
		t.Errorf("bad certificate: %d", code)
	}
	if code, _ := ask("wrong-secret", `{"username":"alice","password":"right-password-1"}`); code != http.StatusForbidden {
		t.Errorf("wrong secret: %d", code)
	}
	if code, _ := ask("link-secret", `{"username":"alice","password":""}`); code != http.StatusUnauthorized {
		t.Errorf("no password: %d", code)
	}

	// Guests: any other name, with or without a password or certificate;
	// EdgeTAK users' names (in any case) still need their password.
	s.Store.UpdateMumble(func(x *store.MumbleSettings) error { x.Guests = true; return nil })
	for _, body := range []string{`{"username":"visitor","password":""}`, `{"username":"visitor","password":"x"}`,
		`{"username":"visitor","password":"","cert":"not a certificate"}`} {
		if code, _ := ask("link-secret", body); code != http.StatusNotFound {
			t.Errorf("guest %s: %d", body, code)
		}
	}
	for _, body := range []string{`{"username":"alice","password":""}`, `{"username":"ALICE","password":"wrong"}`,
		`{"username":"bob","password":"","cert":"not a certificate"}`} {
		if code, _ := ask("link-secret", body); code != http.StatusUnauthorized {
			t.Errorf("user's name as a guest %s: %d", body, code)
		}
	}
	if code, out := ask("link-secret", `{"username":"alice","password":"right-password-1"}`); code != http.StatusOK || out["name"] != "alice" {
		t.Errorf("alice with guests on: %d %v", code, out)
	}
	if code, _ := ask("wrong-secret", `{"username":"visitor","password":""}`); code != http.StatusForbidden {
		t.Errorf("guest, wrong secret: %d", code)
	}
	s.Store.UpdateMumble(func(x *store.MumbleSettings) error { x.Guests = false; return nil })

	s.Store.UpdateUser("alice", func(u *store.User) error { u.Disabled = true; return nil })
	if code, _ := ask("link-secret", `{"username":"alice","password":"right-password-1"}`); code != http.StatusUnauthorized {
		t.Errorf("disabled user: %d", code)
	}
}
