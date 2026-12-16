package web

import (
	"net/http"
	"slices"
	"strings"
)

// Who sees whom (Groups → Who sees whom): everything that sends and
// receives through groups, with the groups it receives (in) and sends to
// (out). A sees B when one of B's out groups is one of A's in groups: the
// router's only rule, for positions, chat (direct messages too), markers
// and drawings. The console works out the rest.

type visMember struct {
	Key      string   `json:"key"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // "user", "anonymous", "mesh", "meshtastic", "udp" or "extension"
	In       []string `json:"in"`
	Out      []string `json:"out"`
	Off      []string `json:"off,omitempty"` // memberships switched off on the device ("group:IN")
	Admin    bool     `json:"admin,omitempty"`
	Online   int      `json:"online,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

func visList(l []string) []string { return nonNil(slices.Clone(l)) }

func (s *Server) visibilityView() map[string]any {
	anon := s.Cfg.AnonymousGroup
	online := map[string]int{}
	anonOnline := 0
	if s.Router != nil {
		for _, c := range s.Router.Clients() {
			if c.Username == "" {
				anonOnline++
			} else {
				online[c.Username]++
			}
		}
	}
	members := []visMember{}
	for _, u := range s.Store.Users() {
		in, out := u.Effective(anon)
		members = append(members, visMember{Key: "u:" + u.Username, Name: u.Username, Kind: "user", In: visList(in), Out: visList(out),
			Off: u.Inactive, Admin: u.Admin, Online: online[u.Username], Disabled: u.Disabled})
	}
	slices.SortFunc(members, func(a, b visMember) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	// Devices without an account: plain TCP, and certificates whose name
	// isn't a user.
	members = append(members, visMember{Key: "anon", Name: "Anonymous devices", Kind: "anonymous", In: []string{anon}, Out: []string{anon}, Online: anonOnline})
	if m := s.Store.Mesh().Normalized(anon); m.Enabled {
		members = append(members, visMember{Key: "mesh", Name: "ATAK mesh (multicast)", Kind: "mesh", In: visList(m.ToMesh), Out: []string{m.Group}})
	}
	if m := s.Store.Meshtastic().Normalized(anon); m.Enabled {
		members = append(members, visMember{Key: "meshtastic", Name: "Meshtastic radio", Kind: "meshtastic", In: visList(m.ToMesh), Out: []string{m.Group}})
	}
	if u := s.Store.UDPInput().Normalized(anon); u.Enabled {
		members = append(members, visMember{Key: "udp", Name: "UDP CoT input", Kind: "udp", In: []string{}, Out: []string{u.Group}})
	}
	s.ext.mu.Lock()
	for _, sess := range s.ext.sessions {
		if sess.tap == nil {
			continue
		}
		in, out := s.extensionGroups(sess.m)
		members = append(members, visMember{Key: "ext:" + sess.m.ID, Name: firstNonEmpty(sess.m.Name, sess.m.ID), Kind: "extension", In: visList(in), Out: visList(out)})
	}
	s.ext.mu.Unlock()
	groups := []string{anon}
	for _, g := range s.Store.Groups() {
		if g.Name != anon {
			groups = append(groups, g.Name)
		}
	}
	return map[string]any{"members": members, "groups": groups, "anonymous_group": anon}
}

func (s *Server) visibilityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/visibility", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.visibilityView())
	}))
}
