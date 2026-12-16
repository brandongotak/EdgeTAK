package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/store"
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
	// Fixed: why the diagram can't change this user's groups ("directory"
	// or "event"); bridges are changed in their own settings.
	Fixed string `json:"fixed,omitempty"`
}

func visList(l []string) []string { return nonNil(slices.Clone(l)) }

func (s *Server) visibilityView() map[string]any { return s.visibilityOf(s.Store.Users()) }

// visibilityOf is the view with users as given (the saved ones, or a
// change being previewed).
func (s *Server) visibilityOf(users []*store.User) map[string]any {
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
	for _, u := range users {
		in, out := u.Effective(anon)
		m := visMember{Key: "u:" + u.Username, Name: u.Username, Kind: "user", In: visList(in), Out: visList(out),
			Off: u.Inactive, Admin: u.Admin, Online: online[u.Username], Disabled: u.Disabled}
		switch {
		case u.Source == "ldap":
			m.Fixed = "directory"
		case u.Event != "":
			m.Fixed = "event"
		}
		members = append(members, m)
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
	locked := s.lockedGroups()
	if locked == nil {
		locked = []string{}
	}
	return map[string]any{"members": members, "groups": groups, "anonymous_group": anon, "locked": locked}
}

// visChange turns one direction of a user's membership in a group on or
// off (nil: leaves it).
type visChange struct {
	User  string `json:"user"`
	Group string `json:"group"`
	In    *bool  `json:"in,omitempty"`
	Out   *bool  `json:"out,omitempty"`
}

// apply makes the change to u. Turning a direction on also turns it back
// on if the user had switched it off on their device.
func (c visChange) apply(u *store.User) {
	d := u.Direction(c.Group)
	in, out := d == "both" || d == "in", d == "both" || d == "out"
	if c.In != nil {
		in = *c.In
	}
	if c.Out != nil {
		out = *c.Out
	}
	switch {
	case in && out:
		d = "both"
	case in:
		d = "in"
	case out:
		d = "out"
	default:
		d = ""
	}
	u.SetDirection(c.Group, d)
	u.Inactive = slices.DeleteFunc(slices.Clone(u.Inactive), func(x string) bool {
		return c.In != nil && *c.In && x == c.Group+":IN" || c.Out != nil && *c.Out && x == c.Group+":OUT"
	})
}

// changeVisibility applies changes made in the diagram (or, dryRun,
// returns the view as it would be after them).
func (s *Server) changeVisibility(w http.ResponseWriter, r *http.Request, id *identity, dryRun bool) {
	var req struct {
		Changes []visChange `json:"changes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || len(req.Changes) == 0 || len(req.Changes) > 100 {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	for _, c := range req.Changes {
		u, ok := s.Store.User(c.User)
		switch {
		case !ok:
			jsonError(w, http.StatusBadRequest, "no such user: "+c.User)
			return
		case u.Source == "ldap":
			jsonError(w, http.StatusBadRequest, c.User+" gets their groups from the directory; change them there")
			return
		case u.Event != "":
			jsonError(w, http.StatusBadRequest, c.User+" is an event account: its groups come from its event")
			return
		}
		if _, ok := s.Store.Group(c.Group); !ok {
			jsonError(w, http.StatusBadRequest, "no such group: "+c.Group)
			return
		}
		if s.refuseLocked(w, c.Group) {
			return
		}
	}
	if dryRun {
		users := s.Store.Users()
		for _, c := range req.Changes {
			for _, u := range users {
				if u.Username == c.User {
					c.apply(u)
				}
			}
		}
		writeJSON(w, http.StatusOK, s.visibilityOf(users))
		return
	}
	changed := map[string]bool{}
	for _, c := range req.Changes {
		if _, err := s.Store.UpdateUser(c.User, func(u *store.User) error { c.apply(u); return nil }); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		changed[c.User] = true
		s.Log.Info("membership changed (who sees whom)", "admin", id.Username, "user", c.User, "group", c.Group, "in", c.In, "out", c.Out)
	}
	for u := range changed {
		s.applyUserGroups(u)
	}
	writeJSON(w, http.StatusOK, s.visibilityView())
}

// setMemberUntil sets or clears the date a member leaves a group.
func (s *Server) setMemberUntil(w http.ResponseWriter, r *http.Request, id *identity) {
	group, user := r.PathValue("name"), r.PathValue("user")
	var req struct {
		Until string `json:"until"` // RFC 3339; "" clears it
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	var until time.Time
	if req.Until != "" {
		t, err := time.Parse(time.RFC3339, req.Until)
		if err != nil {
			jsonError(w, http.StatusBadRequest, "invalid date")
			return
		}
		if !t.After(time.Now()) {
			jsonError(w, http.StatusBadRequest, "the end date must be in the future")
			return
		}
		until = t
	}
	if u, ok := s.Store.User(user); ok && !store.MembershipPolicy(u) {
		jsonError(w, http.StatusBadRequest, "directory and event accounts get their groups elsewhere")
		return
	}
	if s.refuseLocked(w, group) {
		return
	}
	if _, err := s.Store.SetMemberUntil(user, group, until); err != nil {
		jsonError(w, http.StatusNotFound, user+" is not in "+group)
		return
	}
	s.Log.Info("member end date set", "admin", id.Username, "user", user, "group", group, "until", req.Until)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) visibilityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/visibility", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.visibilityView())
	}))
	mux.HandleFunc("POST /admin/api/visibility/change", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) { s.changeVisibility(w, r, id, false) }))
	mux.HandleFunc("POST /admin/api/visibility/preview", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) { s.changeVisibility(w, r, id, true) }))
	mux.HandleFunc("PUT /admin/api/groups/{name}/members/{user}/until", s.admin(s.setMemberUntil))
}
