package web

// Group policies: how members join (default access), auto-join for new
// users, a membership length after which members leave, and a lock against
// changes by hand. The policies apply to local users; directory users get
// their groups from the directory and event accounts from their event.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/audit"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

const (
	groupExpiryEvery = 10 * time.Minute
	maxMemberDays    = 3650
)

func (s *Server) groupPolicyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /admin/api/groups/{name}/policy", s.admin(s.setGroupPolicy))
	mux.HandleFunc("POST /admin/api/groups/{name}/add-everyone", s.admin(s.addEveryone))
}

func (s *Server) setGroupPolicy(w http.ResponseWriter, r *http.Request, id *identity) {
	name := r.PathValue("name")
	var req struct {
		DefaultAccess string `json:"default_access"`
		AutoJoin      bool   `json:"auto_join"`
		MemberDays    int    `json:"member_days"`
		Locked        bool   `json:"locked"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	switch req.DefaultAccess {
	case "both":
		req.DefaultAccess = ""
	case "", "in", "out":
	default:
		jsonError(w, http.StatusBadRequest, "default access must be both, in or out")
		return
	}
	if req.MemberDays < 0 || req.MemberDays > maxMemberDays {
		jsonError(w, http.StatusBadRequest, fmt.Sprintf("membership length is 0 (no limit) to %d days", maxMemberDays))
		return
	}
	if name == s.Cfg.AnonymousGroup && (req.AutoJoin || req.MemberDays > 0) {
		jsonError(w, http.StatusBadRequest, "users without groups are already in the anonymous group; it has no auto-join or membership length")
		return
	}
	g, err := s.Store.UpdateGroupPolicy(name, func(g *store.Group) error {
		g.DefaultAccess, g.AutoJoin, g.MemberDays, g.Locked = req.DefaultAccess, req.AutoJoin, req.MemberDays, req.Locked
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		jsonError(w, http.StatusNotFound, "group not found")
		return
	} else if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Log.Info("group policy changed", "admin", id.Username, "group", name, "default_access", g.Access(),
		"auto_join", g.AutoJoin, "member_days", g.MemberDays, "locked", g.Locked)
	if g.MemberDays > 0 {
		s.ExpireGroupMemberships(time.Now()) // members joined long ago leave now
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) addEveryone(w http.ResponseWriter, r *http.Request, id *identity) {
	name := r.PathValue("name")
	if s.refuseLocked(w, name) {
		return
	}
	added, err := s.Store.AddEveryone(name)
	if errors.Is(err, store.ErrNotFound) {
		jsonError(w, http.StatusNotFound, "group not found")
		return
	} else if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, u := range added {
		s.applyUserGroups(u)
	}
	s.Log.Info("added everyone to a group", "admin", id.Username, "group", name, "added", len(added))
	if added == nil {
		added = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

// groupLocked reports whether name is a locked group.
func (s *Server) groupLocked(name string) bool {
	g, ok := s.Store.Group(name)
	return ok && g.Locked
}

// refuseLocked answers 409 when name is a locked group.
func (s *Server) refuseLocked(w http.ResponseWriter, name string) bool {
	if !s.groupLocked(name) {
		return false
	}
	jsonError(w, http.StatusConflict, fmt.Sprintf("%s is locked: unlock it in its policies (Groups) to change it", name))
	return true
}

// lockedGroups lists the locked groups. (Read it before Store.UpdateUser:
// the store is locked while its function runs.)
func (s *Server) lockedGroups() []string {
	var locked []string
	for _, g := range s.Store.Groups() {
		if g.Locked {
			locked = append(locked, g.Name)
		}
	}
	slices.Sort(locked)
	return locked
}

// lockedChange names a locked group whose membership differs between two
// versions of a user ("" if none).
func lockedChange(locked []string, before, after *store.User) string {
	for _, g := range locked {
		b := ""
		if before != nil {
			b = before.Direction(g)
		}
		if b != after.Direction(g) {
			return g
		}
	}
	return ""
}

// errLocked is a change refused because it touches a locked group.
type errLocked string

func (e errLocked) Error() string {
	return fmt.Sprintf("%s is locked: unlock it in its policies (Groups) to change who is in it", string(e))
}

// autoJoin puts a new user in the auto-join groups.
func (s *Server) autoJoin(username string) {
	joined, err := s.Store.AutoJoin(username)
	if err != nil {
		s.Log.Warn("auto-join failed", "user", username, "err", err)
		return
	}
	if len(joined) > 0 {
		s.Log.Info("user joined auto-join groups", "user", username, "groups", joined)
		s.applyUserGroups(username)
	}
}

// groupPolicyStart ends memberships as their groups' membership length runs out.
func (s *Server) groupPolicyStart(ctx context.Context) {
	go func() {
		s.ExpireGroupMemberships(time.Now())
		t := time.NewTicker(groupExpiryEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.ExpireGroupMemberships(time.Now())
			}
		}
	}()
}

// ExpireGroupMemberships removes members whose time in a group is up.
func (s *Server) ExpireGroupMemberships(now time.Time) {
	expired, err := s.Store.ExpireMemberships(now)
	if err != nil {
		s.Log.Warn("group membership expiry failed", "err", err)
		return
	}
	users := map[string]bool{}
	for _, e := range expired {
		why := "the group's membership length ran out"
		if e.Own {
			why = "the member's end date came"
		}
		s.Log.Info("group membership ended", "user", e.User, "group", e.Group, "why", why)
		s.Audit.Add(audit.Entry{Actor: "EdgeTAK", Action: "Ended a group membership", Target: e.User + " in " + e.Group,
			Details: why})
		users[e.User] = true
	}
	for u := range users {
		s.applyUserGroups(u)
	}
}
