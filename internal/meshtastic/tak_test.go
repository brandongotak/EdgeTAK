package meshtastic

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
)

func golden(t *testing.T, name string) (wire []byte, want *cot.Event) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".bin")
	if err != nil {
		t.Fatal(err)
	}
	x, err := os.ReadFile("testdata/" + name + ".xml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(x)
	if i := strings.Index(s, "?>"); i >= 0 {
		s = s[i+2:]
	}
	ev, err := cot.ParseXML([]byte(strings.TrimSpace(s)))
	if err != nil {
		t.Fatal(err)
	}
	return b, ev
}

// The SDK's own test vectors, compressed with its dictionaries.
func TestDecodeGolden(t *testing.T) {
	now := time.Now()
	for _, name := range []string{"pli_basic", "pli_full", "geochat_simple", "geochat_broadcast", "geochat_dm", "emergency_911", "emergency_cancel"} {
		t.Run(name, func(t *testing.T) {
			wire, want := golden(t, name)
			m, err := decodeV2(wire)
			if err != nil {
				t.Fatal(err)
			}
			ev := m.event(now)
			if ev == nil {
				t.Fatalf("no event from %+v", m)
			}
			if ev.Type != want.Type {
				t.Errorf("type %q, want %q", ev.Type, want.Type)
			}
			if d := ev.Lat - want.Lat; d > 1e-6 || d < -1e-6 {
				t.Errorf("lat %v, want %v", ev.Lat, want.Lat)
			}
			if d := ev.Lon - want.Lon; d > 1e-6 || d < -1e-6 {
				t.Errorf("lon %v, want %v", ev.Lon, want.Lon)
			}
			switch {
			case strings.HasPrefix(name, "pli"):
				if ev.UID != want.UID || ev.Callsign() != want.Callsign() {
					t.Errorf("uid %q callsign %q, want %q %q", ev.UID, ev.Callsign(), want.UID, want.Callsign())
				}
			case strings.HasPrefix(name, "geochat"):
				got, ok := parseGeoChat(ev)
				exp, ok2 := parseGeoChat(want)
				if !ok || !ok2 {
					t.Fatalf("not a chat: %v %v\n%s", ok, ok2, ev.XML())
				}
				if got.Text != exp.Text || got.Sender != exp.Sender || got.Callsign != exp.Callsign || got.Room != exp.Room {
					t.Errorf("chat %+v, want %+v", got, exp)
				}
				if (len(ev.Dests()) > 0) != (exp.Room != allChatRooms) {
					t.Errorf("direct message dests %v for room %q", ev.Dests(), exp.Room)
				}
			case strings.HasPrefix(name, "emergency"):
				if ev.UID != want.UID {
					t.Errorf("uid %q, want %q", ev.UID, want.UID)
				}
				if got, exp := detailAttr(ev, "link", "uid"), detailAttr(want, "link", "uid"); got != exp {
					t.Errorf("link %q, want %q", got, exp)
				}
			}
		})
	}
}

func TestDecodeUnsupported(t *testing.T) {
	for _, name := range []string{"aircraft_adsb", "marker_spot"} {
		wire, _ := golden(t, name)
		m, err := decodeV2(wire) // aircraft: the second dictionary
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "marker_spot" && m.event(time.Now()) != nil {
			t.Errorf("%s: a marker became an event", name)
		}
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	now := time.Now()
	ev := cot.NewEvent("a-f-G-U-C", "ANDROID-1", "m-g", 5*time.Minute)
	ev.Lat, ev.Lon, ev.Hae = 51.5, -0.12, 30
	ev.Detail.Contact = &cot.Contact{Callsign: "VIPER", Endpoint: "*:-1:stcp"}
	ev.Detail.Group = &cot.Group{Name: "Dark Blue", Role: "Team Lead"}
	ev.Detail.Status = &cot.Status{Battery: 77}
	ev.Detail.Track = &cot.Track{Speed: 2.5, Course: 90}
	for _, v2 := range []bool{true, false} {
		b := encodePLI(ev, v2, now)
		var m msg
		var err error
		if v2 {
			m, err = decodeV2(b)
		} else {
			m, err = decodeV1(b)
		}
		if err != nil {
			t.Fatal(err)
		}
		got := m.event(now)
		if got == nil || got.UID != "ANDROID-1" || got.Callsign() != "VIPER" || got.Detail.Group.Name != "Dark Blue" ||
			got.Detail.Group.Role != "Team Lead" || got.Detail.Status.Battery != 77 || got.Lat != 51.5 || got.Lon != -0.12 {
			t.Fatalf("v2=%v: %s", v2, got.XML())
		}
		if v2 && (got.Detail.Track.Speed != 2.5 || got.Detail.Track.Course != 90) {
			t.Errorf("track %+v", got.Detail.Track)
		}
	}

	long := strings.Repeat("é", 300)
	c := geoChat{Sender: "ANDROID-1", Callsign: "VIPER", Room: "!0000abcd", RoomName: "Node", MsgID: "m1", Text: long}
	for _, v2 := range []bool{true, false} {
		b := encodeChat(c, 51.5, -0.12, v2, now)
		if len(b) > maxWire {
			t.Fatalf("v2=%v: %d bytes", v2, len(b))
		}
		var m msg
		if v2 {
			m, _ = decodeV2(b)
		} else {
			m, _ = decodeV1(b)
		}
		if m.Kind != "chat" || m.To != "!0000abcd" || !strings.HasPrefix(long, strings.TrimSuffix(m.Text, "…")) {
			t.Fatalf("v2=%v: %+v", v2, m)
		}
		if !strings.HasSuffix(m.Text, "…") {
			t.Error("cut text not marked")
		}
	}

	alert := cot.NewEvent("b-a-o-tbl", "ANDROID-1-9-1-1", "h-e", time.Minute)
	alert.Detail.Contact = &cot.Contact{Callsign: "VIPER-Alert"}
	alert.Detail.XML = `<link uid="ANDROID-1" relation="p-p" type="a-f-G-U-C"/><emergency type="911 Alert">VIPER</emergency>`
	alert.Changed()
	m, err := decodeV2(encodeEmergency(alert, now))
	if err != nil || m.Kind != "emergency" || m.EmergencyType != 1 || m.Authoring != "ANDROID-1" {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestChatUID(t *testing.T) {
	for _, c := range []struct{ uid, sender, room, id string }{
		{"GeoChat.ANDROID-1.All Chat Rooms.abc", "ANDROID-1", allChatRooms, "abc"},
		{"GeoChat.ANDROID-1.ANDROID-2.abc", "ANDROID-1", "ANDROID-2", "abc"},
		{"GeoChat.!a1b2c3d4.!0000abcd.00000001", "!a1b2c3d4", "!0000abcd", "00000001"},
	} {
		s, r, id := chatUID(c.uid)
		if s != c.sender || r != c.room || id != c.id {
			t.Errorf("%s: %q %q %q", c.uid, s, r, id)
		}
	}
}
