package udpin

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

func sa(uid, callsign string) string {
	now := time.Now().UTC()
	return `<?xml version="1.0" encoding="UTF-8"?><event version="2.0" uid="` + uid + `" type="a-f-G-U-C" how="m-g" time="` +
		now.Format(time.RFC3339) + `" start="` + now.Format(time.RFC3339) + `" stale="` + now.Add(time.Minute).Format(time.RFC3339) +
		`"><point lat="1" lon="2" hae="0" ce="9" le="9"/><detail><contact callsign="` + callsign + `"/></detail></event>`
}

type rig struct {
	in   *Input
	r    *router.Router
	user *router.Client
	addr net.Addr
}

func newRig(t *testing.T, set store.UDPInputSettings) *rig {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	g := &rig{r: router.New(log, true)}
	g.user = router.NewClient("u", "tls", "alice", []string{"Cyan"}, []string{"Cyan"}, nil)
	g.r.Register(g.user)
	g.in = &Input{Router: g.r, Log: log, AnonGroup: "__ANON__",
		Listen: func(ctx context.Context, _ string) (net.PacketConn, error) {
			c, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err == nil {
				g.addr = c.LocalAddr()
			}
			return c, err
		}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	g.in.Start(ctx, set)
	return g
}

func (g *rig) send(t *testing.T, b []byte) {
	t.Helper()
	c, err := net.Dial("udp4", g.addr.String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(b); err != nil {
		t.Fatal(err)
	}
}

func drain(c *router.Client) []*cot.Event {
	var out []*cot.Event
	for {
		select {
		case ev := <-c.Queue():
			out = append(out, ev)
		case <-time.After(100 * time.Millisecond):
			return out
		}
	}
}

func TestUDPInput(t *testing.T) {
	g := newRig(t, store.UDPInputSettings{Enabled: true, Group: "Cyan"})
	drain(g.user)
	g.send(t, []byte(sa("sensor-1", "Sensor 1")))
	got := drain(g.user)
	if len(got) != 1 || got[0].UID != "sensor-1" {
		t.Fatalf("got %v", got)
	}
	// TAK Protocol.
	ev, err := cot.ParseXML([]byte(sa("sensor-2", "Sensor 2")[strings.Index(sa("x", "y"), "<event"):]))
	if err != nil {
		t.Fatal(err)
	}
	g.send(t, append([]byte{0xbf, 0x01, 0xbf}, ev.TakMessage()...))
	if got := drain(g.user); len(got) != 1 || got[0].UID != "sensor-2" {
		t.Fatalf("protobuf: %v", got)
	}
	// Junk, and a connected device's own UID, are not passed on.
	g.send(t, []byte("hello"))
	own := strings.Replace(sa("u", "alice"), `<contact `, `<contact endpoint="*:-1:stcp" `, 1)
	ev, _ = cot.ParseXML([]byte(own[strings.Index(own, "<event"):]))
	g.user.Observe(ev) // alice's device is "u"
	g.send(t, []byte(sa("u", "alice")))
	if got := drain(g.user); len(got) != 0 {
		t.Fatalf("spoofed a connected device: %v", got)
	}
	if a, ok := g.in.From("sensor-1"); !ok || a.String() != "127.0.0.1" {
		t.Errorf("sensor-1 came from %v %v", a, ok)
	}
	st := g.in.Status()
	if !st.Running || st.Received != 2 || st.Unreadable != 1 || st.Ignored != 1 || len(st.Senders) != 1 || st.Senders[0].Addr != "127.0.0.1" {
		t.Errorf("status %+v", st)
	}
}

func TestUDPInputAllow(t *testing.T) {
	g := newRig(t, store.UDPInputSettings{Enabled: true, Group: "Cyan", Allow: []string{"10.0.0.0/8"}})
	drain(g.user)
	g.send(t, []byte(sa("sensor-1", "Sensor 1")))
	if got := drain(g.user); len(got) != 0 {
		t.Fatalf("not allowed, but got %v", got)
	}
	if st := g.in.Status(); st.Refused != 1 {
		t.Errorf("status %+v", st)
	}
	// Turned off: the socket closes.
	g.in.Apply(store.UDPInputSettings{})
	if st := g.in.Status(); st.Running {
		t.Error("still running")
	}
}
