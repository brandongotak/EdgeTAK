package web

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

func multipartReq(t *testing.T, method, path, name string, data []byte) *http.Request {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	r := httptest.NewRequest(method, path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

// TestProfileAudience: profiles aimed at users and devices, the preview of
// what a device gets, and export/import.
func TestProfileAudience(t *testing.T) {
	s := policyServer(t)
	s.PackageDir = filepath.Join(t.TempDir(), "packages")
	s.Cfg.ServerName = "test"
	for _, u := range []struct {
		name   string
		groups []string
	}{{"bob", []string{"Red"}}, {"carol", nil}} {
		if _, err := s.Store.CreateUser(u.name, "a-long-password", u.groups, false); err != nil {
			t.Fatal(err)
		}
	}
	admin := &identity{Username: "admin", Admin: true}

	for _, bad := range []string{`"users":["nobody"]`, `"devices":["bad uid/1"]`} {
		if w := call(t, s.saveProfile, "POST", "/", `{"name":"x","active":true,`+bad+`}`, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s accepted: %d %s", bad, w.Code, w.Body)
		}
	}
	w := call(t, s.saveProfile, "POST", "/", `{"name":"Team lead","active":true,"on_enrollment":true,"on_connect":true,
		"users":["carol","carol"],"devices":["ANDROID-dev1"],"prefs":[{"key":"locationTeam","type":"string","value":"Cyan"}]}`, nil)
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	var p store.DeviceProfile
	json.Unmarshal(w.Body.Bytes(), &p)
	if !slices.Equal(p.Users, []string{"carol"}) || !slices.Equal(p.Devices, []string{"ANDROID-dev1"}) {
		t.Fatalf("saved %+v", p)
	}
	uw := httptest.NewRecorder()
	ur := multipartReq(t, "POST", "/", "tiles.xml", []byte("<customMapSource/>"))
	ur.SetPathValue("id", p.ID)
	s.addProfileFile(uw, ur, admin)
	if uw.Code != http.StatusOK {
		t.Fatal("upload", uw.Code, uw.Body)
	}
	p, _ = s.Store.DeviceProfile(p.ID)

	bob, _ := s.Store.User("bob")
	carol, _ := s.Store.User("carol")
	for _, c := range []struct {
		u      *store.User
		device string
		want   bool
	}{{bob, "", false}, {bob, "ANDROID-other", false}, {bob, "ANDROID-dev1", true}, {carol, "", true}, {carol, "ANDROID-x", true}} {
		if got := s.profileApplies(p, s.fromUser(c.u), c.device); got != c.want {
			t.Errorf("%s on %q: %v", c.u.Username, c.device, got)
		}
	}
	if users, _ := s.profileTargets(p); users != 1 {
		t.Errorf("reach %d users", users)
	}

	preview := func(q string) (out struct {
		Profiles []string
		Files    []previewFile
	}) {
		w := call(t, s.previewProfile, "GET", "/?"+q, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("preview %s: %d %s", q, w.Code, w.Body)
		}
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if got := preview("user=bob&kind=enrollment"); len(got.Profiles) != 0 {
		t.Errorf("bob's other device gets %v", got.Profiles)
	}
	got := preview("user=bob&device=ANDROID-dev1&kind=enrollment")
	if !slices.Equal(got.Profiles, []string{"Team lead"}) {
		t.Fatalf("bob's dev1 gets %v", got.Profiles)
	}
	found := false
	for _, f := range got.Files {
		if f.From == "Team lead" && strings.HasSuffix(f.Name, ".pref") {
			found = slices.Contains(f.Settings, previewSetting{Key: "locationTeam", Value: "Cyan"})
		}
	}
	if !found {
		t.Errorf("preview files %+v", got.Files)
	}
	if w := call(t, s.previewProfile, "GET", "/?user=nobody", "", nil); w.Code != http.StatusBadRequest {
		t.Errorf("unknown user: %d", w.Code)
	}

	// Export, then import: a copy, turned off, minus a user this server
	// no longer has.
	ew := call(t, s.exportProfile, "GET", "/", "", map[string]string{"id": p.ID})
	if ew.Code != http.StatusOK {
		t.Fatal("export", ew.Code)
	}
	if err := s.Store.DeleteUser("carol"); err != nil {
		t.Fatal(err)
	}
	if q, _ := s.Store.DeviceProfile(p.ID); len(q.Users) != 0 {
		t.Errorf("deleted user still in the profile: %v", q.Users)
	}
	iw := httptest.NewRecorder()
	s.importProfile(iw, multipartReq(t, "POST", "/", "p.zip", ew.Body.Bytes()), admin)
	if iw.Code != http.StatusOK {
		t.Fatal("import", iw.Code, iw.Body)
	}
	var res struct {
		Profile store.DeviceProfile `json:"profile"`
		LeftOut []string            `json:"left_out"`
	}
	json.Unmarshal(iw.Body.Bytes(), &res)
	ip := res.Profile
	if ip.ID == p.ID || ip.Active || ip.Name != "Team lead (imported)" || len(ip.Prefs) != 1 || len(ip.Files) != 1 ||
		ip.Files[0].SHA256 != p.Files[0].SHA256 || !slices.Equal(ip.Devices, []string{"ANDROID-dev1"}) {
		t.Errorf("imported %+v", ip)
	}
	if !slices.Equal(res.LeftOut, []string{"user carol"}) {
		t.Errorf("left out %v", res.LeftOut)
	}

	// Not a profile; and one aimed only at people who aren't here.
	bw := httptest.NewRecorder()
	s.importProfile(bw, multipartReq(t, "POST", "/", "x.zip", []byte("not a zip")), admin)
	if bw.Code != http.StatusBadRequest {
		t.Errorf("junk imported: %d", bw.Code)
	}
	w = call(t, s.saveProfile, "POST", "/", `{"name":"Bob only","active":true,"users":["bob"]}`, nil)
	json.Unmarshal(w.Body.Bytes(), &p)
	ew = call(t, s.exportProfile, "GET", "/", "", map[string]string{"id": p.ID})
	s.Store.DeleteUser("bob")
	bw = httptest.NewRecorder()
	s.importProfile(bw, multipartReq(t, "POST", "/", "p.zip", ew.Body.Bytes()), admin)
	if bw.Code != http.StatusBadRequest || !strings.Contains(bw.Body.String(), "user bob") {
		t.Errorf("profile for nobody imported: %d %s", bw.Code, bw.Body)
	}
}
