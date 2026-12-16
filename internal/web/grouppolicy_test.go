package web

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/logbuf"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

func policyServer(t *testing.T) *Server {
	t.Helper()
	s := guardServer(t)
	s.Router = router.New(s.Log, true)
	s.Cfg.AnonymousGroup = "__ANON__"
	for _, g := range []string{"Cyan", "Red"} {
		if _, err := s.Store.CreateGroup(g, ""); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func call(t *testing.T, h func(http.ResponseWriter, *http.Request, *identity), method, path, body string, pv map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range pv {
		r.SetPathValue(k, v)
	}
	w := httptest.NewRecorder()
	h(w, r, &identity{Username: "admin", Admin: true})
	return w
}

func dir(s *Server, user, group string) string {
	u, _ := s.Store.User(user)
	return u.Direction(group)
}

func TestGroupPolicies(t *testing.T) {
	s := policyServer(t)
	g := map[string]string{"name": "Cyan"}
	if w := call(t, s.setGroupPolicy, "PUT", "/", `{"default_access":"in","auto_join":true,"member_days":0}`, g); w.Code != http.StatusNoContent {
		t.Fatalf("policy: %d %s", w.Code, w.Body)
	}
	if w := call(t, s.setGroupPolicy, "PUT", "/", `{"default_access":"sideways"}`, g); w.Code != http.StatusBadRequest {
		t.Errorf("bad access accepted: %d", w.Code)
	}

	// Auto-join: a new user joins Cyan receive-only, as well as the groups given.
	if w := call(t, s.createUser, "POST", "/", `{"username":"bob","password":"bob-password","groups":["Red"]}`, nil); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if dir(s, "bob", "Cyan") != "in" || dir(s, "bob", "Red") != "both" {
		t.Errorf("bob: %s %s", dir(s, "bob", "Cyan"), dir(s, "bob", "Red"))
	}
	// Directory users and event accounts don't auto-join.
	s.Store.UpsertDirectoryUser("dave", "cn=dave", nil, nil)
	if j, _ := s.Store.AutoJoin("dave"); j != nil || dir(s, "dave", "Cyan") != "" {
		t.Errorf("directory user joined %v", j)
	}

	// Add everyone: alice (made by guardServer) joins with the default access.
	w := call(t, s.addEveryone, "POST", "/", ``, g)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"alice"`) || strings.Contains(w.Body.String(), "dave") || dir(s, "alice", "Cyan") != "in" {
		t.Errorf("add everyone: %d %s", w.Code, w.Body)
	}

	// Lock: no changes by hand.
	if w := call(t, s.setGroupPolicy, "PUT", "/", `{"default_access":"in","auto_join":true,"locked":true}`, g); w.Code != http.StatusNoContent {
		t.Fatal(w.Code)
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"remove member": call(t, s.removeMember, "DELETE", "/", ``, map[string]string{"name": "Cyan", "user": "bob"}),
		"add member":    call(t, s.setMember, "PUT", "/", `{"direction":"both"}`, map[string]string{"name": "Cyan", "user": "dave"}),
		"rename":        call(t, s.updateGroup, "PATCH", "/", `{"name":"Teal"}`, g),
		"delete":        call(t, s.deleteGroup, "DELETE", "/", ``, g),
		"add everyone":  call(t, s.addEveryone, "POST", "/", ``, g),
		"user groups":   call(t, s.updateUser, "PATCH", "/", `{"groups_in":[]}`, map[string]string{"name": "bob"}),
		"new user":      call(t, s.createUser, "POST", "/", `{"username":"carol","password":"carol-password","groups":["Cyan"]}`, nil),
	} {
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "locked") {
			t.Errorf("%s while locked: %d %s", name, w.Code, w.Body)
		}
	}
	if dir(s, "bob", "Cyan") != "in" {
		t.Error("bob's locked membership changed")
	}
	// Other changes to bob still work, and auto-join still runs.
	if w := call(t, s.updateUser, "PATCH", "/", `{"groups":["Red"],"groups_in":["Cyan"],"admin":true}`, map[string]string{"name": "bob"}); w.Code != http.StatusOK {
		t.Errorf("unrelated change refused: %d %s", w.Code, w.Body)
	}
	if w := call(t, s.createUser, "POST", "/", `{"username":"erin","password":"erin-password"}`, nil); w.Code != http.StatusCreated || dir(s, "erin", "Cyan") != "in" {
		t.Errorf("auto-join into a locked group: %d %s", w.Code, w.Body)
	}
}

func TestGroupMembershipExpiry(t *testing.T) {
	s := policyServer(t)
	s.Store.CreateUser("bob", "bob-password", []string{"Red", "Cyan"}, false)
	s.Store.UpsertDirectoryUser("dave", "cn=dave", []string{"Red"}, nil)
	if w := call(t, s.setGroupPolicy, "PUT", "/", `{"member_days":2}`, map[string]string{"name": "Red"}); w.Code != http.StatusNoContent {
		t.Fatal(w.Code)
	}
	// Renamed groups keep the join time.
	s.Store.UpdateGroup("Red", "Ruby", "")
	s.ExpireGroupMemberships(time.Now().Add(47 * time.Hour))
	if dir(s, "bob", "Ruby") != "both" {
		t.Fatal("expired too early")
	}
	var groups []store.GroupInfo = s.Store.Groups()
	i := slices.IndexFunc(groups, func(g store.GroupInfo) bool { return g.Name == "Ruby" })
	if m := groups[i].Members; len(m) != 2 || m[0].Username != "bob" || m[0].Expires.IsZero() || !m[1].Expires.IsZero() {
		t.Errorf("members: %+v", m)
	}
	s.ExpireGroupMemberships(time.Now().Add(49 * time.Hour))
	if dir(s, "bob", "Ruby") != "" || dir(s, "bob", "Cyan") != "both" || dir(s, "dave", "Ruby") != "both" {
		t.Errorf("after expiry: bob %q/%q dave %q", dir(s, "bob", "Ruby"), dir(s, "bob", "Cyan"), dir(s, "dave", "Ruby"))
	}
	// A membership from before the policy (no join time) starts counting now.
	s.Store.UpdateUser("bob", func(u *store.User) error { u.Groups = append(u.Groups, "Ruby"); return nil })
	s.Store.UpdateUser("bob", func(u *store.User) error { delete(u.Joined, "Ruby"); return nil })
	s.ExpireGroupMemberships(time.Now())
	if u, _ := s.Store.User("bob"); u.Joined["Ruby"].IsZero() {
		t.Error("no join time recorded")
	}
}

func TestServerLogAPI(t *testing.T) {
	s := policyServer(t)
	s.Logs = logbuf.New(100)
	s.Log = slog.New(s.Logs.Handler(slog.NewTextHandler(io.Discard, nil)))
	s.Log.Info("started", "port", 8089)
	s.Log.Warn("disk nearly full", "free", "2 GB")
	s.Log.Error("restore failed", "err", "bad file")
	type view struct {
		Entries  []logbuf.Entry `json:"entries"`
		Matching int            `json:"matching"`
		Counts   map[string]int `json:"counts_24h"`
	}
	get := func(url string) view {
		w := call(t, s.serverLog, "GET", url, ``, nil)
		var v view
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %v", url, w.Code, err)
		}
		return v
	}
	v := get("/admin/api/logs?level=warn")
	if len(v.Entries) != 2 || v.Entries[0].Msg != "disk nearly full" || v.Counts["error"] != 1 || v.Counts["warn"] != 1 {
		t.Errorf("log: %+v", v)
	}
	if v := get("/admin/api/logs?q=PORT"); v.Matching != 1 || v.Entries[0].Msg != "started" {
		t.Errorf("search: %+v", v)
	}
	w := call(t, s.downloadServerLog, "GET", "/admin/api/logs/download", ``, nil)
	if !strings.Contains(w.Body.String(), `level=ERROR msg="restore failed" err="bad file"`) || !strings.Contains(w.Header().Get("Content-Disposition"), "edgetak-log-") {
		t.Errorf("download: %s", w.Body)
	}
}
