package router

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
)

func sa(uid, callsign, extra string) string {
	return fmt.Sprintf(`<event version="2.0" uid="%s" type="a-f-G-U-C" how="m-g" time="2026-10-26T00:00:00Z" start="2026-10-26T00:00:00Z" stale="2099-01-01T00:00:00Z"><point lat="1" lon="2" hae="0" ce="9" le="9"/><detail><contact callsign="%s"%s/></detail></event>`, uid, callsign, extra)
}

func TestRelayedDevices(t *testing.T) {
	c := NewClient("10.20.0.5:5000", "tcp", "", nil, nil, nil)
	c.Observe(event(t, sa("GW-1", "Gateway", ` endpoint="*:-1:stcp"`)))
	c.Observe(event(t, sa("RADIO-1", "Radio 1", ` endpoint="10.20.0.9:4242:tcp"`)))
	c.Observe(event(t, sa("RADIO-2", "Radio 2", ` endpoint="*:-1:stcp"`)))
	c.Observe(event(t, tracker)) // a marker: a callsign but no device info
	if uid, _ := c.Identity(); uid != "GW-1" {
		t.Fatalf("identity %q", uid)
	}
	got := map[string]string{}
	for _, r := range c.Relayed() {
		got[r.UID] = r.Callsign
	}
	if len(got) != 2 || got["RADIO-1"] != "Radio 1" || got["RADIO-2"] != "Radio 2" {
		t.Errorf("relayed: %v", got)
	}
}

func TestTapDevices(t *testing.T) {
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)), true)
	tap := NewClient("meshtastic", "meshtastic", "meshtastic", []string{"A"}, []string{"A"}, nil)
	r.AddTap(tap)
	r.Route(tap, event(t, sa("NODE-1", "Node 1", ` endpoint="*:-1:stcp"`)))
	r.Route(tap, event(t, tracker))
	devs := r.TapDevices()
	if len(devs) != 1 || devs[0].Ev.UID != "NODE-1" || devs[0].Tap != tap || devs[0].At.IsZero() {
		t.Fatalf("tap devices: %+v", devs)
	}
	r.RemoveTap(tap)
	if devs := r.TapDevices(); len(devs) != 0 {
		t.Errorf("after removal: %d", len(devs))
	}
}
