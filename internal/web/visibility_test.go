package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

func TestVisibility(t *testing.T) {
	s := policyServer(t)
	s.Store.UpdateUser("alice", func(u *store.User) error { u.Groups = []string{"Cyan"}; return nil })
	s.Store.CreateUser("bob", "bob-password", nil, false)
	s.Store.UpdateUser("bob", func(u *store.User) error {
		u.GroupsIn, u.GroupsOut = []string{"Cyan"}, []string{"Red"}
		u.Inactive = []string{"Red:OUT"}
		return nil
	})
	s.Store.SetUDPInput(store.UDPInputSettings{Enabled: true, Group: "Red"})
	var v struct {
		Members []visMember `json:"members"`
	}
	b, _ := json.Marshal(s.visibilityView())
	json.Unmarshal(b, &v)
	find := func(key string) visMember {
		i := slices.IndexFunc(v.Members, func(m visMember) bool { return m.Key == key })
		if i < 0 {
			t.Fatalf("no %s in %+v", key, v.Members)
		}
		return v.Members[i]
	}
	if a := find("u:alice"); !slices.Equal(a.In, []string{"Cyan"}) || !slices.Equal(a.Out, []string{"Cyan"}) {
		t.Errorf("alice %+v", a)
	}
	// bob switched sending to Red off on his device.
	if b := find("u:bob"); !slices.Equal(b.In, []string{"Cyan"}) || len(b.Out) != 0 || !slices.Equal(b.Off, []string{"Red:OUT"}) {
		t.Errorf("bob %+v", b)
	}
	if u := find("udp"); len(u.In) != 0 || !slices.Equal(u.Out, []string{"Red"}) {
		t.Errorf("udp %+v", u)
	}
	if a := find("anon"); !slices.Equal(a.In, []string{"__ANON__"}) {
		t.Errorf("anon %+v", a)
	}
}

func TestVisibilityChange(t *testing.T) {
	s := policyServer(t)
	s.Store.UpdateUser("alice", func(u *store.User) error { u.Groups = []string{"Cyan"}; return nil })
	s.Store.CreateUser("bob", "bob-password", nil, false)
	s.Store.UpdateUser("bob", func(u *store.User) error {
		u.GroupsIn, u.GroupsOut = []string{"Cyan"}, []string{"Red"}
		u.Inactive = []string{"Red:OUT"}
		return nil
	})
	change := func(path, body string) (int, []visMember) {
		w := call(t, func(w http.ResponseWriter, r *http.Request, id *identity) {
			s.changeVisibility(w, r, id, path == "preview")
		}, "POST", "/", body, nil)
		var v struct{ Members []visMember }
		json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v.Members
	}
	member := func(ms []visMember, key string) visMember {
		for _, m := range ms {
			if m.Key == key {
				return m
			}
		}
		t.Fatalf("no %s", key)
		return visMember{}
	}
	// Let alice see bob: bob sends to Cyan too. A preview changes nothing.
	code, ms := change("preview", `{"changes":[{"user":"bob","group":"Cyan","out":true}]}`)
	if code != http.StatusOK || !slices.Contains(member(ms, "u:bob").Out, "Cyan") {
		t.Fatalf("preview: %d %+v", code, member(ms, "u:bob"))
	}
	if b, _ := s.Store.User("bob"); b.Direction("Cyan") != "in" {
		t.Fatalf("preview saved: %s", b.Direction("Cyan"))
	}
	if code, _ = change("change", `{"changes":[{"user":"bob","group":"Cyan","out":true}]}`); code != http.StatusOK {
		t.Fatal(code)
	}
	if b, _ := s.Store.User("bob"); b.Direction("Cyan") != "both" {
		t.Errorf("bob in Cyan: %s", b.Direction("Cyan"))
	}
	// Turning a direction on undoes switching it off on the device.
	change("change", `{"changes":[{"user":"bob","group":"Red","out":true}]}`)
	if b, _ := s.Store.User("bob"); len(b.Inactive) != 0 {
		t.Errorf("inactive %v", b.Inactive)
	}
	// Turning both off leaves the group.
	change("change", `{"changes":[{"user":"bob","group":"Cyan","in":false,"out":false}]}`)
	if b, _ := s.Store.User("bob"); b.Direction("Cyan") != "" {
		t.Errorf("bob still in Cyan: %s", b.Direction("Cyan"))
	}
	// Locked groups and directory users are refused.
	s.Store.UpdateGroupPolicy("Cyan", func(g *store.Group) error { g.Locked = true; return nil })
	if code, _ = change("change", `{"changes":[{"user":"bob","group":"Cyan","in":true}]}`); code != http.StatusConflict {
		t.Errorf("locked: %d", code)
	}
	s.Store.UpsertDirectoryUser("dora", "cn=dora", []string{"Red"}, nil)
	if code, _ = change("change", `{"changes":[{"user":"dora","group":"Red","in":false}]}`); code != http.StatusBadRequest {
		t.Errorf("directory user: %d", code)
	}
}

func TestMemberUntil(t *testing.T) {
	s := policyServer(t)
	s.Store.UpdateUser("alice", func(u *store.User) error { u.Groups = []string{"Cyan", "Red"}; return nil })
	set := func(group, body string) int {
		return call(t, s.setMemberUntil, "PUT", "/", body, map[string]string{"name": group, "user": "alice"}).Code
	}
	soon := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	if c := set("Cyan", `{"until":"`+soon+`"}`); c != http.StatusNoContent {
		t.Fatal(c)
	}
	if c := set("Cyan", `{"until":"2001-01-01T00:00:00Z"}`); c != http.StatusBadRequest {
		t.Errorf("past date: %d", c)
	}
	if c := set("Teal", `{"until":"`+soon+`"}`); c != http.StatusNotFound {
		t.Errorf("not a member: %d", c)
	}
	for _, g := range s.Store.Groups() {
		if g.Name == "Cyan" && (len(g.Members) != 1 || g.Members[0].Until.IsZero() || g.Members[0].Expires.IsZero()) {
			t.Errorf("member %+v", g.Members)
		}
	}
	// Nothing ends yet; three days on, Cyan does and Red doesn't.
	if ex, _ := s.Store.ExpireMemberships(time.Now()); len(ex) != 0 {
		t.Errorf("ended early: %v", ex)
	}
	ex, _ := s.Store.ExpireMemberships(time.Now().Add(72 * time.Hour))
	if len(ex) != 1 || ex[0].Group != "Cyan" || !ex[0].Own {
		t.Errorf("expired %+v", ex)
	}
	if u, _ := s.Store.User("alice"); u.Direction("Cyan") != "" || u.Direction("Red") != "both" || len(u.Until) != 0 {
		t.Errorf("alice %+v", u)
	}
	// Clearing it.
	set("Red", `{"until":"`+soon+`"}`)
	set("Red", `{"until":""}`)
	if u, _ := s.Store.User("alice"); len(u.Until) != 0 {
		t.Errorf("not cleared: %v", u.Until)
	}
}
