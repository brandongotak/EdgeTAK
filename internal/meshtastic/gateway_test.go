package meshtastic

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/brandongotak/EdgeTAK/internal/cot"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

const (
	myNum    = 0x0000a11e
	plainNum = 0x0000beef
	takNum   = 0x00001234
)

// fakeRadio answers the client API on one end of a pipe like a radio on
// firmware 2.8: its configuration and node list, then packets handed to it.
type fakeRadio struct {
	conn net.Conn
	mu   sync.Mutex
	sent []Packet
}

func (f *fakeRadio) send(fromRadio []byte) { f.conn.Write(frame(fromRadio)) }

func (f *fakeRadio) serve(t *testing.T) {
	fr := newFrameReader(f.conn, nil)
	for {
		b, err := fr.Next()
		if err != nil {
			return
		}
		walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
			switch num {
			case 1:
				p, _, err := decodePacket(v)
				if err == nil {
					f.mu.Lock()
					f.sent = append(f.sent, p)
					f.mu.Unlock()
				}
			case 3:
				f.config(uint32(n))
			}
			return nil
		})
	}
}

func nodeInfo(num uint32, long, short string, lat, lon float64, heard time.Time) []byte {
	var user, pos, ni []byte
	user = addString(user, 1, NodeID(num))
	user = addString(user, 2, long)
	user = addString(user, 3, short)
	if lat != 0 {
		pos = addFixed32(pos, 1, uint32(int32(lat*1e7)))
		pos = addFixed32(pos, 2, uint32(int32(lon*1e7)))
	}
	ni = addVarint(ni, 1, uint64(num))
	ni = addBytes(ni, 2, user)
	if pos != nil {
		ni = addBytes(ni, 3, pos)
	}
	ni = addFixed32(ni, 5, uint32(heard.Unix()))
	return addBytes(nil, 4, ni)
}

func (f *fakeRadio) config(nonce uint32) {
	f.send(addBytes(nil, 3, addVarint(nil, 1, myNum)))
	f.send(addBytes(nil, 13, addString(nil, 1, "2.8.1.abcdef0")))
	f.send(nodeInfo(myNum, "EdgeTAK Gateway", "ETAK", 0, 0, time.Now()))
	f.send(nodeInfo(plainNum, "Hilltop", "HILL", 51.5, -0.1, time.Now().Add(-10*time.Minute)))
	f.send(addBytes(nil, 5, addBytes(nil, 6, addVarint(nil, 8, 5))))
	var ch []byte
	ch = addBytes(ch, 2, addString(nil, 3, "LongFast"))
	ch = addVarint(ch, 3, 1)
	f.send(addBytes(nil, 10, ch))
	f.conn.Write([]byte("INFO  | 12:00:00 Radio log line, between frames\n"))
	f.send(addVarint(nil, 7, uint64(nonce)))
}

// hear makes the radio pass on a packet from the mesh.
func (f *fakeRadio) hear(from, to uint32, channel uint32, id uint32, port uint64, payload []byte) {
	var data, mp []byte
	data = addVarint(data, 1, port)
	data = addBytes(data, 2, payload)
	mp = addFixed32(mp, 1, from)
	mp = addFixed32(mp, 2, to)
	mp = addVarint(mp, 3, uint64(channel))
	mp = addBytes(mp, 4, data)
	mp = addFixed32(mp, 6, id)
	f.send(addBytes(nil, 2, mp))
}

func (f *fakeRadio) take() []Packet {
	time.Sleep(80 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

type grig struct {
	g     *Gateway
	radio *fakeRadio
	r     *router.Router
	alice *router.Client
}

func aliceSA() *cot.Event {
	ev, _ := cot.ParseXML([]byte(`<event version="2.0" uid="ANDROID-alice" type="a-f-G-U-C" how="m-g" time="2026-10-26T00:00:00Z" start="2026-10-26T00:00:00Z" stale="2099-01-01T00:00:00Z"><point lat="3" lon="4" hae="10" ce="9" le="9"/><detail><contact callsign="ALICE" endpoint="*:-1:stcp"/><__group name="Red" role="HQ"/><takv device="y" platform="ATAK-CIV" os="34" version="5.6"/></detail></event>`))
	return ev
}

func newGRig(t *testing.T, set store.MeshtasticSettings) *grig {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := router.New(log, true)
	a, b := net.Pipe()
	radio := &fakeRadio{conn: b}
	go radio.serve(t)
	g := &Gateway{Router: r, Log: log, AnonGroup: "__ANON__",
		Dial: func(context.Context, string, string) (io.ReadWriteCloser, error) { return a, nil }}
	alice := router.NewClient("u", "tls", "alice", []string{"Cyan"}, []string{"Cyan"}, nil)
	r.Register(alice)
	alice.Observe(aliceSA())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); g.stop(); a.Close(); b.Close() })
	set.Enabled, set.Group, set.Address = true, "Cyan", "radio"
	g.Start(ctx, set)
	for i := 0; i < 100 && !g.Status().Connected; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !g.Status().Connected {
		t.Fatalf("not connected: %+v", g.Status())
	}
	return &grig{g, radio, r, alice}
}

func drain(c *router.Client) []*cot.Event {
	var out []*cot.Event
	for {
		select {
		case ev := <-c.Queue():
			out = append(out, ev)
		case <-time.After(60 * time.Millisecond):
			return out
		}
	}
}

func all() store.MeshtasticSettings {
	return store.MeshtasticSettings{SendPositions: true, SendChat: true, SendAlerts: true, SendText: true, ShowNodes: true}
}

func TestFromMesh(t *testing.T) {
	g := newGRig(t, all())
	st := g.g.Status()
	if st.Radio == nil || st.Radio.LongName != "EdgeTAK Gateway" || st.Radio.HopLimit != 5 || st.Protocol != "TAK v2" ||
		len(st.Channels) != 1 || st.Channels[0].Name != "LongFast" {
		t.Fatalf("status %+v %+v", st, st.Radio)
	}
	// A radio the radio heard lately is on the map at once.
	got := drain(g.alice)
	if len(got) != 1 || got[0].UID != "!0000beef" || got[0].Callsign() != "Hilltop" {
		t.Fatalf("seeded %v", got)
	}

	// An ATAK plugin user's position (v2, compressed).
	pli, _ := os.ReadFile("testdata/pli_basic.bin")
	g.radio.hear(takNum, Broadcast, 0, 1, portATAKv2, pli)
	got = drain(g.alice)
	if len(got) != 1 || got[0].UID != "testnode" || got[0].Callsign() != "testnode" {
		t.Fatalf("TAK position %v", got)
	}
	// The same packet again (relayed) is dropped; so is its radio's plain
	// position while it sends TAK.
	g.radio.hear(takNum, Broadcast, 0, 1, portATAKv2, pli)
	var pos []byte
	pos = addFixed32(pos, 1, uint32(int32(10e7)))
	pos = addFixed32(pos, 2, uint32(int32(20e7)))
	g.radio.hear(takNum, Broadcast, 0, 2, portPosition, pos)
	if got := drain(g.alice); len(got) != 0 {
		t.Errorf("duplicates: %v", got)
	}

	// Channel text becomes GeoChat in All Chat Rooms; another channel's doesn't.
	g.radio.hear(plainNum, Broadcast, 0, 3, portText, []byte("anyone on?"))
	g.radio.hear(plainNum, Broadcast, 1, 4, portText, []byte("secret channel"))
	got = drain(g.alice)
	if len(got) != 1 || got[0].Type != "b-t-f" {
		t.Fatalf("text %v", got)
	}
	c, ok := parseGeoChat(got[0])
	if !ok || c.Text != "anyone on?" || c.Sender != "!0000beef" || c.Callsign != "Hilltop" || c.Room != allChatRooms {
		t.Errorf("chat %+v", c)
	}
	if st := g.g.Status(); st.FromMesh != 3 || len(st.Nodes) != 2 {
		t.Errorf("status %+v", st)
	}
}

func TestToMesh(t *testing.T) {
	g := newGRig(t, all())
	drain(g.alice)
	g.radio.take()

	// Alice's position, at most once per PositionSeconds.
	g.r.Route(g.alice, aliceSA())
	g.r.Route(g.alice, aliceSA())
	sent := g.radio.take()
	if len(sent) != 1 || sent[0].Port != portATAKv2 || sent[0].To != Broadcast || sent[0].HopLimit != 5 {
		t.Fatalf("positions sent %+v", sent)
	}
	m, err := decodeV2(sent[0].Payload)
	if err != nil || m.UID != "ANDROID-alice" || m.Callsign != "ALICE" || m.Team != "Red" || m.Role != "HQ" {
		t.Fatalf("PLI %+v %v", m, err)
	}

	// Chat to All Chat Rooms: as GeoChat and as text.
	chat := chatEvent(time.Now(), "ANDROID-alice", "ALICE", allChatRooms, "", "m1", "radio check")
	g.r.Route(g.alice, chat)
	sent = g.radio.take()
	if len(sent) != 2 || sent[0].Port != portATAKv2 || sent[1].Port != portText || string(sent[1].Payload) != "ALICE: radio check" {
		t.Fatalf("chat sent %+v", sent)
	}
	if m, _ := decodeV2(sent[0].Payload); m.Kind != "chat" || m.Text != "radio check" || m.Callsign != "ALICE" {
		t.Errorf("GeoChat %+v", m)
	}

	// A direct message to a plain radio goes to it alone, as text; its
	// answer comes back to Alice alone.
	dm := chatEvent(time.Now(), "ANDROID-alice", "ALICE", "!0000beef", "Hilltop", "m2", "you there?")
	g.r.Route(g.alice, dm)
	sent = g.radio.take()
	if len(sent) != 1 || sent[0].To != plainNum || sent[0].Port != portText || !sent[0].WantAck {
		t.Fatalf("direct sent %+v", sent)
	}
	drain(g.alice)
	g.radio.hear(plainNum, myNum, 0, 9, portText, []byte("yes"))
	got := drain(g.alice)
	if len(got) != 1 || len(got[0].Dests()) != 1 || got[0].Dests()[0].UID != "ANDROID-alice" {
		t.Fatalf("answer %v", got)
	}

	// A direct message between server users never goes to the mesh.
	other := chatEvent(time.Now(), "ANDROID-alice", "ALICE", "ANDROID-bob", "BOB", "m3", "private")
	g.r.Route(g.alice, other)
	if sent := g.radio.take(); len(sent) != 0 {
		t.Errorf("server-only message sent: %+v", sent)
	}

	// An emergency: once, however often ATAK repeats it.
	alert := cot.NewEvent("b-a-o-tbl", "ANDROID-alice-9-1-1", "h-e", time.Minute)
	alert.Lat, alert.Lon = 3, 4
	alert.Detail.Contact = &cot.Contact{Callsign: "ALICE-Alert"}
	alert.Detail.XML = `<link uid="ANDROID-alice" relation="p-p" type="a-f-G-U-C"/><emergency type="911 Alert">ALICE</emergency>`
	alert.Changed()
	g.r.Route(g.alice, alert)
	g.r.Route(g.alice, alert)
	sent = g.radio.take()
	if len(sent) != 2 || !strings.HasPrefix(string(sent[1].Payload), "911 Alert: ALICE") {
		t.Fatalf("alert sent %+v", sent)
	}

	// What came from the mesh isn't sent back to it.
	g.radio.hear(plainNum, Broadcast, 0, 20, portText, []byte("hello"))
	if sent := g.radio.take(); len(sent) != 0 {
		t.Errorf("echoed: %+v", sent)
	}
}

func TestSettingsLimitWhatsSent(t *testing.T) {
	g := newGRig(t, store.MeshtasticSettings{SendChat: true})
	drain(g.alice)
	if got := drain(g.alice); len(got) != 0 {
		t.Fatalf("nodes shown with ShowNodes off: %v", got)
	}
	g.r.Route(g.alice, aliceSA())
	g.r.Route(g.alice, chatEvent(time.Now(), "ANDROID-alice", "ALICE", allChatRooms, "", "m1", "hi"))
	sent := g.radio.take()
	if len(sent) != 1 || sent[0].Port != portATAKv2 {
		t.Fatalf("sent %+v", sent)
	}
}

func (f *fakeRadio) routing(from uint32, request uint32, errorReason uint64) {
	var data, mp []byte
	data = addVarint(data, 1, portRouting)
	data = addBytes(data, 2, protowire.AppendVarint(protowire.AppendTag(nil, 3, protowire.VarintType), errorReason))
	data = addFixed32(data, 6, request)
	mp = addFixed32(mp, 1, from)
	mp = addFixed32(mp, 2, myNum)
	mp = addBytes(mp, 4, data)
	mp = addFixed32(mp, 6, randUint32())
	f.send(addBytes(nil, 2, mp))
}

func TestDirectMessageReports(t *testing.T) {
	g := newGRig(t, all())
	drain(g.alice)
	g.radio.take()
	notes := func() []string {
		time.Sleep(50 * time.Millisecond)
		var out []string
		for _, l := range g.g.Status().Log {
			if strings.HasPrefix(l, "EdgeTAK: direct") {
				out = append(out, l)
			}
		}
		return out
	}
	// Delivered: our radio's "sent" first, then the recipient's ack.
	g.r.Route(g.alice, chatEvent(time.Now(), "ANDROID-alice", "ALICE", "!0000beef", "", "a", "one"))
	sent := g.radio.take()
	if len(sent) != 1 {
		t.Fatalf("sent %+v", sent)
	}
	g.radio.routing(myNum, sent[0].ID, 0)
	if n := notes(); len(n) != 0 {
		t.Fatalf("our radio's own ack counted: %v", n)
	}
	g.radio.routing(plainNum, sent[0].ID, 0)
	// Not delivered: our radio gives up.
	g.r.Route(g.alice, chatEvent(time.Now(), "ANDROID-alice", "ALICE", "!0000beef", "", "b", "two"))
	sent = g.radio.take()
	g.radio.routing(myNum, sent[0].ID, 0)
	g.radio.routing(myNum, sent[0].ID, 5)
	n := notes()
	if len(n) != 2 || !strings.HasSuffix(n[0], "!0000beef delivered") || !strings.HasSuffix(n[1], "not delivered: no answer after retries") {
		t.Fatalf("notes %v", n)
	}

	// Node info renames a radio.
	var user []byte
	user = addString(user, 1, NodeID(plainNum))
	user = addString(user, 2, "Hilltop Relay")
	g.radio.hear(plainNum, Broadcast, 0, 77, portNodeInfo, user)
	time.Sleep(50 * time.Millisecond)
	for _, nv := range g.g.Status().Nodes {
		if nv.ID == "!0000beef" && nv.LongName != "Hilltop Relay" {
			t.Errorf("name %q", nv.LongName)
		}
	}
}

func TestFirmwareAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"2.8.0.abc": true, "2.7.15.1": false, "3.0.0": true, "": false, "2.10.1": true} {
		if firmwareAtLeast(v, 2, 8) != want {
			t.Errorf("%q", v)
		}
	}
}
