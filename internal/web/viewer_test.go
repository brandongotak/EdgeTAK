package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

// TestReadOnlyAdmin: a read-only administrator opens the console and sees
// what an administrator sees, but changes nothing, can't download backups
// or connection packages, and has no admin powers outside the console.
func TestReadOnlyAdmin(t *testing.T) {
	s := guardServer(t)
	if _, err := s.Store.UpdateUser("alice", func(u *store.User) error { u.Viewer = true; return nil }); err != nil {
		t.Fatal(err)
	}
	req := func(method, path string) (*identity, *httptest.ResponseRecorder) {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "192.0.2.10:4000"
		r.TLS = &tls.ConnectionState{}
		r.SetBasicAuth("alice", "right-password-1")
		w := httptest.NewRecorder()
		return s.adminIdentity(w, r), w
	}
	id, w := req("GET", "/admin/api/users")
	if id == nil || !id.Admin || !id.Viewer {
		t.Fatalf("GET: %+v %d %s", id, w.Code, w.Body)
	}
	for _, c := range []struct{ method, path string }{
		{"PUT", "/admin/api/mesh"}, {"POST", "/admin/api/users"}, {"DELETE", "/admin/api/users/bob"},
		{"GET", "/admin/api/backup/download"}, {"GET", "/admin/api/backups/x.zip"}, {"GET", "/admin/api/connection-package"},
	} {
		if id, w := req(c.method, c.path); id != nil || w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %+v %d", c.method, c.path, id, w.Code)
		}
	}
	for _, p := range []string{"/admin/api/network/ping", "/admin/api/me/2fa/setup"} {
		if id, w := req("POST", p); id == nil {
			t.Errorf("%s refused: %d %s", p, w.Code, w.Body)
		}
	}
	// Outside the console (Marti API, missions, packages) they're a user.
	if u := s.userIdentity("alice"); u.Admin || !u.Viewer {
		t.Errorf("device identity %+v", u)
	}

	// An ordinary user isn't let in at all.
	s.Store.UpdateUser("alice", func(u *store.User) error { u.Viewer = false; return nil })
	if id, w := req("GET", "/admin/api/users"); id != nil || w.Code != http.StatusForbidden {
		t.Errorf("user: %+v %d", id, w.Code)
	}
}

func TestUserRoles(t *testing.T) {
	s := policyServer(t)
	name := map[string]string{"name": "bob"}
	if w := call(t, s.createUser, "POST", "/", `{"username":"bob","password":"bob-password","viewer":true}`, nil); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"viewer": true`) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	role := func() (bool, bool) { u, _ := s.Store.User("bob"); return u.Admin, u.Viewer }
	if w := call(t, s.updateUser, "PATCH", "/", `{"admin":true}`, name); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	if a, v := role(); !a || v {
		t.Errorf("made admin: admin %v viewer %v", a, v)
	}
	call(t, s.updateUser, "PATCH", "/", `{"viewer":true}`, name)
	if a, v := role(); a || !v {
		t.Errorf("made read-only: admin %v viewer %v", a, v)
	}
	call(t, s.updateUser, "PATCH", "/", `{"admin":false,"viewer":false}`, name)
	if a, v := role(); a || v {
		t.Errorf("made a user: admin %v viewer %v", a, v)
	}
	// Not yourself.
	if w := call(t, s.updateUser, "PATCH", "/", `{"viewer":true}`, map[string]string{"name": "admin"}); w.Code != http.StatusBadRequest {
		t.Errorf("self: %d", w.Code)
	}
}

func TestUDPInputAPI(t *testing.T) {
	s := policyServer(t)
	if w := call(t, s.udpInputPut, "PUT", "/", `{"enabled":false,"port":9999,"group":"Cyan","allow":["10.0.0.0/8"," 192.168.1.5 ",""]}`, nil); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := s.Store.UDPInput(); got.Port != 9999 || got.Group != "Cyan" || len(got.Allow) != 2 || got.Allow[1] != "192.168.1.5" {
		t.Errorf("saved %+v", got)
	}
	for _, body := range []string{`{"port":70000}`, `{"group":"Nope"}`, `{"allow":["nonsense"]}`} {
		if w := call(t, s.udpInputPut, "PUT", "/", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s accepted: %d", body, w.Code)
		}
	}
	// A renamed group follows.
	if _, err := s.Store.UpdateGroup("Cyan", "Teal", ""); err != nil {
		t.Fatal(err)
	}
	if g := s.Store.UDPInput().Group; g != "Teal" {
		t.Errorf("group after rename: %s", g)
	}
}
