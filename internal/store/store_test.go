package store

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestEffectiveGroups(t *testing.T) {
	u := &User{}
	if in, out := u.Effective("__ANON__"); !slices.Equal(in, []string{"__ANON__"}) || !slices.Equal(out, []string{"__ANON__"}) {
		t.Errorf("no groups = %v %v", in, out)
	}
	u.SetDirection("Ops", "both")
	u.SetDirection("Intel", "in")
	u.SetDirection("Cmd", "out")
	in, out := u.Effective("__ANON__")
	if !slices.Equal(in, []string{"Ops", "Intel"}) || !slices.Equal(out, []string{"Ops", "Cmd"}) {
		t.Errorf("effective = in %v out %v", in, out)
	}
	u.SetDirection("Ops", "in") // changing direction replaces the old one
	if u.Direction("Ops") != "in" || slices.Contains(u.Groups, "Ops") {
		t.Errorf("direction change: %+v", u)
	}
	u.SetDirection("Ops", "")
	if u.Direction("Ops") != "" {
		t.Error("removal failed")
	}
	// Receive-only users send nowhere (they are not put in __ANON__).
	ro := &User{GroupsIn: []string{"Ops"}}
	if _, out := ro.Effective("__ANON__"); len(out) != 0 {
		t.Errorf("receive-only out = %v", out)
	}
}

func TestGroupLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.CreateUser("a", "password-a", []string{"Ops"}, false) // creates the Ops record implicitly
	s.CreateUser("b", "password-b", nil, false)
	if _, ok := s.Group("Ops"); !ok {
		t.Fatal("group not created from user membership")
	}
	if err := s.SetMembership("Ops", "b", "in"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMembership("Nope", "b", "in"); err == nil {
		t.Error("membership in unknown group accepted")
	}
	members := func(name string) []Member {
		for _, g := range s.Groups() {
			if g.Name == name {
				return g.Members
			}
		}
		return nil
	}
	if m := members("Ops"); len(m) != 2 || m[0].Username != "a" || m[0].Direction != "both" || m[1].Username != "b" || m[1].Direction != "in" {
		t.Errorf("members = %v", m)
	}

	s.PutPackage(Package{Hash: "h1", Groups: []string{"Ops"}})
	affected, err := s.UpdateGroup("Ops", "Operations", "main team")
	if err != nil || len(affected) != 2 {
		t.Fatalf("rename: %v %v", affected, err)
	}
	if u, _ := s.User("b"); u.Direction("Operations") != "in" {
		t.Errorf("rename lost direction: %+v", u)
	}
	if p, _ := s.Package("h1"); p.Groups[0] != "Operations" {
		t.Errorf("package groups not renamed: %v", p.Groups)
	}
	if _, err := s.UpdateGroup("Operations", "Operations", "desc only"); err != nil {
		t.Errorf("description update: %v", err)
	}

	// Reopen: memberships and group records persist.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := s2.Group("Operations"); !ok || g.Description != "desc only" {
		t.Errorf("reloaded group = %+v", g)
	}
	affected, err = s2.DeleteGroup("Operations")
	if err != nil || len(affected) != 2 {
		t.Fatalf("delete: %v %v", affected, err)
	}
	if u, _ := s2.User("a"); len(u.Groups) != 0 {
		t.Errorf("membership survived delete: %+v", u)
	}
}

func TestAppOffered(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db.json"))
	if err != nil {
		t.Fatal(err)
	}
	api57, api58 := "com.atakmap.app@5.7.0.CIV", "com.atakmap.app@5.8.0.CIV"
	for _, a := range []App{{SHA256: "a", Package: "p", PluginAPI: api57}, {SHA256: "b", Package: "p", PluginAPI: api58}, {SHA256: "c", Package: "q"}} {
		if _, err := s.PutApp(a); err != nil {
			t.Fatal(err)
		}
	}
	offered := func() (ids string) {
		for _, a := range s.Apps() {
			if a.Offered {
				ids += a.SHA256
			}
		}
		return ids
	}
	s.SetAppOffered("a", true)
	s.SetAppOffered("c", true)
	s.SetAppOffered("b", true) // only one per package
	if got := offered(); got != "bc" && got != "cb" {
		t.Errorf("offered = %q", got)
	}
	// A new upload for the same ATAK version takes the chosen build's place.
	s.PutApp(App{SHA256: "b2", Package: "p", PluginAPI: api58})
	if got := offered(); got != "b2c" && got != "cb2" {
		t.Errorf("after replacing = %q", got)
	}
	s.SetAppOffered("b2", false)
	if got := offered(); got != "c" {
		t.Errorf("after turning off = %q", got)
	}
	if err := s.SetAppOffered("nope", true); err != ErrNotFound {
		t.Errorf("missing = %v", err)
	}
}
