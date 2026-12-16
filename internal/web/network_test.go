package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

func TestClassify(t *testing.T) {
	rr := parseRanges([]store.RadioNetwork{
		{ID: "mesh", Ranges: []string{"10.20.0.0/16"}},
		{ID: "one", Ranges: []string{"192.168.1.7", "10.20.5.0/24"}}, // inside mesh: mesh is first
	})
	for ip, want := range map[string]string{
		"10.20.5.1":        "net:mesh",
		"192.168.1.7":      "net:one",
		"::ffff:10.20.0.1": "net:mesh",
		"192.168.1.8":      "local",
		"fe80::1":          "local",
		"100.70.1.2":       "internet", // carrier-grade NAT
		"8.8.8.8":          "internet",
		"127.0.0.1":        "server",
		"::1":              "server",
	} {
		if got := rr.classify(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: got %s, want %s", ip, got, want)
		}
	}
	if got := remoteAddr("[::ffff:10.20.0.1]:4000"); got.String() != "10.20.0.1" {
		t.Errorf("remoteAddr: %s", got)
	}
}

func networkServer(t *testing.T) *Server {
	t.Helper()
	s := guardServer(t)
	s.Router = router.New(s.Log, true)
	return s
}

func callNetwork(t *testing.T, s *Server, h func(http.ResponseWriter, *http.Request, *identity), body string) (int, networkView, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest("PUT", "/", strings.NewReader(body)), &identity{Username: "admin", Admin: true})
	var v networkView
	json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v, w.Body.String()
}

func TestNetworkView(t *testing.T) {
	s := networkServer(t)
	code, _, body := callNetwork(t, s, s.putRadioNetworks, `{"networks":[{"name":"Mesh radios","ranges":["10.20.0.0/16","10.21.0.4"]},{"name":"Bad","ranges":["nope"]}]}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "nope") {
		t.Fatalf("bad range accepted: %d %s", code, body)
	}
	code, v, body := callNetwork(t, s, s.putRadioNetworks, `{"networks":[{"name":" Mesh radios ","ranges":["10.20.1.9/16","10.21.0.4", ""]}]}`)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if len(v.Networks) != 1 || v.Networks[0].Name != "Mesh radios" || !validNetID(v.Networks[0].ID) ||
		strings.Join(v.Networks[0].Ranges, ",") != "10.20.0.0/16,10.21.0.4" {
		t.Fatalf("saved: %+v", v.Networks)
	}
	meshID := "net:" + v.Networks[0].ID

	ev := func(uid, cs, endpoint string) *cot.Event {
		e, err := cot.ParseXML([]byte(`<event version="2.0" uid="` + uid + `" type="a-f-G-U-C" how="m-g" time="2026-10-26T00:00:00Z" start="2026-10-26T00:00:00Z" stale="2099-01-01T00:00:00Z"><point lat="1" lon="2" hae="0" ce="9" le="9"/><detail><contact callsign="` + cs + `" endpoint="` + endpoint + `"/></detail></event>`))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	radio := router.NewClient("10.20.3.4:40000", "tls", "bob", nil, nil, nil)
	s.Router.Register(radio)
	radio.Observe(ev("ANDROID-1", "Bob", "*:-1:stcp"))
	phone := router.NewClient("203.0.113.9:40000", "tls", "carol", nil, nil, nil)
	s.Router.Register(phone)
	gw := router.NewClient("192.168.4.2:40000", "tcp", "", nil, nil, nil)
	s.Router.Register(gw)
	gw.Observe(ev("GW", "Gateway", "*:-1:stcp"))
	gw.Observe(ev("R1", "Radio 1", "10.20.9.9:4242:tcp"))

	_, v, _ = callNetwork(t, s, func(w http.ResponseWriter, r *http.Request, _ *identity) { writeJSON(w, 200, s.networkView()) }, "")
	byUID := map[string]netDevice{}
	for _, d := range v.Devices {
		byUID[firstOf(d.UID, d.User)] = d
	}
	if d := byUID["ANDROID-1"]; d.Network != meshID || d.IP != "10.20.3.4" || d.Client == 0 || d.Lat == nil {
		t.Errorf("radio: %+v", d)
	}
	if d := byUID["carol"]; d.Network != "internet" {
		t.Errorf("phone: %+v", d)
	}
	r1 := byUID["R1"]
	if r1.Gateway == "" || r1.Client != 0 || r1.IP != "10.20.9.9" || r1.Network != "local" {
		t.Errorf("relayed: %+v", r1)
	}
	if len(v.Gateways) != 1 || v.Gateways[0].Key != r1.Gateway || v.Gateways[0].Name != "Gateway" || v.Gateways[0].Device != byUID["GW"].Key {
		t.Errorf("gateways: %+v", v.Gateways)
	}
	var groups []string
	for _, g := range v.Groups {
		groups = append(groups, g.ID)
	}
	if strings.Join(groups, ",") != meshID+",local,internet" {
		t.Errorf("groups: %v", groups)
	}

	// Only addresses on the page can be pinged.
	code, _, body = callNetwork(t, s, s.pingDevices, `{"ips":["8.8.4.4"]}`)
	if code != http.StatusBadRequest {
		t.Errorf("ping of an unknown address: %d %s", code, body)
	}
}

func TestPingLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := pingAll(ctx, []netip.Addr{netip.MustParseAddr("127.0.0.1")}, 2*time.Second)
	r := res[netip.MustParseAddr("127.0.0.1")]
	if r.err != nil {
		t.Skipf("ping isn't available here: %v", r.err)
	}
	if r.rtt <= 0 || r.rtt > 2*time.Second {
		t.Errorf("rtt %v", r.rtt)
	}
}
