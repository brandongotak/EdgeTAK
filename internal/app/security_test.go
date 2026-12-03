package app

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
)

// Fixes from the December 2026 security review.

// A client certificate or basic auth is sent by the browser by itself, so
// another site could make an admin's browser POST to the admin API with
// it: such POSTs need the console's header or a JSON body.
func TestAdminCrossSitePost(t *testing.T) {
	a := startApp(t)
	if _, err := a.Store.CreateUser("root", "password-root", nil, true); err != nil {
		t.Fatal(err)
	}
	cert := enroll(t, a, "root", "password-root")
	hc := &http.Client{Transport: memTransport(&tls.Config{RootCAs: a.CA.Pool(), Certificates: []tls.Certificate{cert}})}
	url := "https://" + a.Addrs["https"] + "/admin/api/users"
	body := `{"username":"mallory","password":"very-secret-pw-1","admin":true}`

	post := func(ct string, header, basic bool) int {
		t.Helper()
		req, _ := http.NewRequest("POST", url, strings.NewReader(body))
		req.Header.Set("Content-Type", ct)
		if header {
			req.Header.Set("X-EdgeTAK", "1")
		}
		if basic {
			req.SetBasicAuth("root", "password-root")
		}
		client := hc
		if basic {
			client = &http.Client{Transport: memTransport(&tls.Config{RootCAs: a.CA.Pool()})}
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
		if st := post(ct, false, false); st != http.StatusForbidden {
			t.Errorf("certificate, %s, no header = %d, want 403", ct, st)
		}
		if st := post(ct, false, true); st != http.StatusForbidden {
			t.Errorf("basic auth, %s, no header = %d, want 403", ct, st)
		}
	}
	if _, ok := a.Store.User("mallory"); ok {
		t.Fatal("a cross-site style POST created a user")
	}
	if st := post("application/json", false, false); st >= 300 {
		t.Errorf("certificate with a JSON body = %d", st)
	}
	a.Store.DeleteUser("mallory")
	if st := post("text/plain", true, false); st >= 300 {
		t.Errorf("certificate with the console header = %d", st)
	}
}

// Missions can't be used to see another group's devices or files, and a
// map item in a mission can only be replaced from where the mission is.
func TestMissionGroups(t *testing.T) {
	a := startApp(t)
	for _, u := range []struct{ name, group string }{{"alice", "Cyan"}, {"eve", "Red"}} {
		if _, err := a.Store.CreateUser(u.name, "password-"+u.name, []string{u.group}, false); err != nil {
			t.Fatal(err)
		}
	}
	aliceCert, eveCert := enroll(t, a, "alice", "password-alice"), enroll(t, a, "eve", "password-eve")
	aliceS, eveS := mustDial(t, a, &aliceCert), mustDial(t, a, &eveCert)
	aliceS.send(sa("ANDROID-alice", "ALICE", "Cyan"))
	eveS.send(sa("ANDROID-eve", "EVE", "Red"))
	marker := cot.NewEvent("a-h-G", "marker-1", "h-g-i-g-o", time.Hour)
	marker.Lat, marker.Lon = 34.5, -117.25
	aliceS.send(marker)
	time.Sleep(200 * time.Millisecond)
	alice, eve := newAPI(t, a, aliceCert), newAPI(t, a, eveCert)
	base := "/Marti/api/missions/"

	// Eve's own mission, with alice's device and marker added by UID.
	eve.want(201, "PUT", base+"spy?creatorUid=ANDROID-eve&group=Red", nil)
	eve.want(200, "PUT", base+"spy/contents?creatorUid=ANDROID-eve", map[string]any{"uids": []string{"ANDROID-alice", "marker-1"}})
	aliceS.send(sa("ANDROID-alice", "ALICE", "Cyan")) // a later position
	time.Sleep(200 * time.Millisecond)
	if _, _, x := eve.do("GET", base+"spy/cot", nil); bytes.Contains(x, []byte("ANDROID-alice")) || bytes.Contains(x, []byte("marker-1")) {
		t.Errorf("eve's mission holds another group's CoT:\n%s", x)
	}
	if st, _, _ := eve.do("GET", "/Marti/api/cot/xml/ANDROID-alice", nil); st == 200 {
		t.Error("eve read alice's position through her mission")
	}

	// A file of another group can't be added.
	file := []byte("cyan plan " + time.Now().String())
	sum := sha256.Sum256(file)
	hash := hex.EncodeToString(sum[:])
	alice.want(200, "POST", "/Marti/sync/upload?name=plan.txt&creatorUid=ANDROID-alice", file)
	m := firstMission(t, eve.want(200, "PUT", base+"spy/contents?creatorUid=ANDROID-eve", map[string]any{"hashes": []string{hash}}))
	if c, _ := m["contents"].([]any); len(c) != 0 {
		t.Errorf("eve added alice's file: %v", c)
	}
	if st, _, _ := eve.do("GET", "/Marti/sync/content?hash="+hash, nil); st == 200 {
		t.Error("eve downloaded alice's file")
	}

	// Alice's mission with her marker: eve (another group) and an anonymous
	// device can't replace it by sending CoT with its UID.
	alice.want(201, "PUT", base+"ops?creatorUid=ANDROID-alice&group=Cyan", nil)
	alice.want(200, "PUT", base+"ops/contents?creatorUid=ANDROID-alice", map[string]any{"uids": []string{"marker-1"}})
	fake := cot.NewEvent("a-f-G", "marker-1", "h-g-i-g-o", time.Hour)
	fake.Lat, fake.Lon = 1, 1
	eveS.send(fake)
	anon := mustDial(t, a, nil)
	anon.send(fake)
	time.Sleep(300 * time.Millisecond)
	_, _, x := alice.do("GET", base+"ops/cot", nil)
	if !bytes.Contains(x, []byte(`uid="marker-1"`)) || bytes.Contains(x, []byte(`type="a-f-G"`)) {
		t.Errorf("mission item after others sent its UID:\n%s", x)
	}
	// Alice moving it still updates it.
	marker.Lat = 35
	marker.Changed()
	aliceS.send(marker)
	time.Sleep(200 * time.Millisecond)
	if _, _, x := alice.do("GET", base+"ops/cot", nil); !bytes.Contains(x, []byte(`lat="35"`)) {
		t.Errorf("alice's own update didn't reach the mission:\n%s", x)
	}
}

// TAK API answers carry device data; opened in a browser, they mustn't run
// script on the console's origin.
func TestMartiSandboxed(t *testing.T) {
	a := startApp(t)
	if _, err := a.Store.CreateUser("alice", "password-alice", []string{"Cyan"}, false); err != nil {
		t.Fatal(err)
	}
	cert := enroll(t, a, "alice", "password-alice")
	hc := &http.Client{Transport: memTransport(&tls.Config{RootCAs: a.CA.Pool(), Certificates: []tls.Certificate{cert}})}
	resp, err := hc.Get("https://" + a.Addrs["https"] + "/Marti/api/version")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("Marti CSP = %q", csp)
	}
}
