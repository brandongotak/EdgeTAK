package web

import (
	"encoding/json"
	"slices"
	"testing"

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
