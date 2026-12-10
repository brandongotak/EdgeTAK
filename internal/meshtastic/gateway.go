// Package meshtastic is EdgeTAK's Meshtastic gateway: a LoRa radio running
// Meshtastic, reached over the network (TCP 4403) or USB, joins EdgeTAK's
// groups. Positions, GeoChat and emergencies from ATAK users on the mesh
// (the Meshtastic ATAK plugin, TAK-role radios), and every other radio's
// position and channel text, come in; server users' GeoChat, emergencies
// and positions go out, rationed, since a LoRa channel carries a few
// hundred bytes a second for everyone on it.
//
// Like the mesh bridge it joins the router as a tap: what it brings in has
// it as the source, so it is never sent back out, and the latest position
// of each radio is replayed to devices connecting later.
package meshtastic

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

const (
	heartbeatEvery = time.Minute
	maxBackoff     = time.Minute
	takRecent      = 15 * time.Minute // a radio that sent TAK lately: its plain positions are left out
	nodeStale      = time.Hour        // a plain radio's marker
	seenWindow     = 10 * time.Minute // duplicate packets (relayed, or over MQTT too)
	replyWindow    = 2 * time.Hour    // a direct text answered goes back to who wrote
	alertEvery     = time.Minute      // ATAK repeats an active alert every few seconds
	posRate        = 1.0 / 15         // positions out: one each 15 s on average…
	posBurst       = 4                // …a few at once
	chatRate       = 1.0 / 3          // chat out
	chatBurst      = 6
	logLines       = 100
)

// Status is what the console shows.
type Status struct {
	Running   bool       `json:"running"`
	Connected bool       `json:"connected"`
	Error     string     `json:"error,omitempty"`
	Since     time.Time  `json:"since,omitzero"`
	Radio     *RadioView `json:"radio,omitempty"`
	Channels  []Channel  `json:"channels"`
	Protocol  string     `json:"protocol,omitempty"` // "TAK v2" or "TAK v1": what it sends
	FromMesh  uint64     `json:"from_mesh"`
	ToMesh    uint64     `json:"to_mesh"`
	Limited   uint64     `json:"limited"` // not sent: airtime limits
	Skipped   uint64     `json:"skipped"` // heard but not carried (receipts, shapes, …)
	Nodes     []NodeView `json:"nodes"`
	Log       []string   `json:"log"`
}

// RadioView is the radio EdgeTAK is connected to.
type RadioView struct {
	ID        string `json:"id"`
	LongName  string `json:"long_name"`
	ShortName string `json:"short_name"`
	Firmware  string `json:"firmware"`
	HopLimit  uint32 `json:"hop_limit"`
}

// NodeView is a radio heard on the mesh.
type NodeView struct {
	ID        string    `json:"id"`
	LongName  string    `json:"long_name,omitempty"`
	ShortName string    `json:"short_name,omitempty"`
	TAK       bool      `json:"tak"`                // sends TAK packets (ATAK plugin, TAK roles)
	Callsign  string    `json:"callsign,omitempty"` // its TAK callsign
	UID       string    `json:"uid,omitempty"`
	LastHeard time.Time `json:"last_heard,omitzero"`
	Position  bool      `json:"position"`
	SNR       float32   `json:"snr,omitempty"`
	Hops      int       `json:"hops"` // -1: unknown
	ViaMQTT   bool      `json:"via_mqtt,omitempty"`
}

type node struct {
	num                 uint32
	long, short         string
	lastHeard           time.Time
	pos                 Position
	snr                 float32
	hops                int
	viaMQTT             bool
	takUID, takCallsign string
	lastTAK             time.Time
	replyUID, replyName string // the server user it last had a direct text from
	replyAt             time.Time
}

func (n *node) name() string { return firstNonEmpty(n.long, n.short, NodeID(n.num)) }

// Gateway is the Meshtastic gateway.
type Gateway struct {
	Router    *router.Router
	Log       *slog.Logger
	AnonGroup string
	Now       func() time.Time // tests
	// Dial connects to the radio (tests: a fake one).
	Dial func(ctx context.Context, kind, address string) (io.ReadWriteCloser, error)

	mu                    sync.Mutex
	parent                context.Context
	cancel                context.CancelFunc
	done                  chan struct{}
	set                   store.MeshtasticSettings
	tap                   *router.Client
	st                    Status
	conn                  io.ReadWriteCloser
	wmu                   sync.Mutex // one frame at a time to the radio
	myNode                uint32
	firmware              string
	hopLimit              uint32
	channels              map[int]Channel
	nodes                 map[uint32]*node
	seen                  map[uint64]time.Time
	lastPos               map[string]time.Time
	lastAlert             map[string]time.Time
	pending               map[uint32]pendingDM // direct messages sent, by packet ID
	posTokens, chatTokens float64
	tokensAt              time.Time
	log                   []string
}

func (g *Gateway) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Start runs the gateway with set (if enabled) until ctx ends.
func (g *Gateway) Start(ctx context.Context, set store.MeshtasticSettings) {
	g.mu.Lock()
	g.parent = ctx
	g.mu.Unlock()
	g.Apply(set)
}

// Apply stops the gateway and starts it again with set.
func (g *Gateway) Apply(set store.MeshtasticSettings) {
	g.stop()
	set = set.Normalized(g.AnonGroup)
	g.mu.Lock()
	g.set = set
	parent := g.parent
	g.mu.Unlock()
	if !set.Enabled || parent == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	tap := router.NewClient("meshtastic", "meshtastic", "meshtastic", set.ToMesh, []string{set.Group}, nil)
	done := make(chan struct{})
	g.mu.Lock()
	g.cancel, g.tap, g.done = cancel, tap, done
	g.st = Status{Running: true, Since: g.now()}
	g.channels, g.nodes = map[int]Channel{}, map[uint32]*node{}
	g.seen, g.lastPos, g.lastAlert = map[uint64]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	g.posTokens, g.chatTokens, g.tokensAt = posBurst, chatBurst, g.now()
	g.log = nil
	g.pending = map[uint32]pendingDM{}
	g.mu.Unlock()
	g.Router.AddTap(tap)
	g.Log.Info("Meshtastic gateway on", "connection", set.Connection, "address", g.address(set), "group", set.Group, "to_mesh", set.ToMesh)
	go func() {
		defer close(done)
		g.run(ctx)
	}()
	go g.sendLoop(ctx, tap)
}

func (g *Gateway) address(set store.MeshtasticSettings) string {
	if set.Connection == "serial" {
		return set.Device
	}
	return set.Address
}

func (g *Gateway) stop() {
	g.mu.Lock()
	cancel, tap, done, conn := g.cancel, g.tap, g.done, g.conn
	g.cancel, g.tap = nil, nil
	g.st.Running, g.st.Connected = false, false
	g.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if conn != nil {
		conn.Close()
	}
	if done != nil {
		<-done
	}
	g.Router.RemoveTap(tap)
	tap.Close()
}

// run keeps a connection to the radio, reconnecting after a failure.
func (g *Gateway) run(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		began := g.now()
		err := g.session(ctx)
		if ctx.Err() != nil {
			return
		}
		g.mu.Lock()
		g.st.Connected = false
		if err != nil {
			g.st.Error = err.Error()
		}
		g.mu.Unlock()
		g.Log.Warn("Meshtastic: radio connection lost", "err", err)
		if g.now().Sub(began) > 2*time.Minute {
			backoff = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func randUint32() uint32 {
	var b [4]byte
	rand.Read(b[:])
	return binary.LittleEndian.Uint32(b[:]) | 1
}

// session connects, asks the radio for its configuration and node list,
// then reads until the connection ends.
func (g *Gateway) session(ctx context.Context) error {
	g.mu.Lock()
	set := g.set
	g.mu.Unlock()
	dial := g.Dial
	if dial == nil {
		dial = Dial
	}
	conn, err := dial(ctx, set.Connection, g.address(set))
	if err != nil {
		return err
	}
	defer conn.Close()
	g.mu.Lock()
	g.conn = conn
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.conn = nil
		g.mu.Unlock()
	}()
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()

	if set.Connection == "serial" {
		// Wake the radio's serial API (the Meshtastic clients do this).
		wake := make([]byte, 32)
		for i := range wake {
			wake[i] = start2
		}
		conn.Write(wake)
	}
	nonce := randUint32()
	if err := g.write(conn, toRadioConfig(nonce)); err != nil {
		return err
	}
	hb := time.NewTicker(heartbeatEvery)
	defer hb.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-hb.C:
				if g.write(conn, toRadioHeartbeat()) != nil {
					return
				}
			}
		}
	}()

	fr := newFrameReader(conn, g.radioLog)
	for {
		payload, err := fr.Next()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if err == io.EOF {
				return fmt.Errorf("the radio closed the connection")
			}
			return err
		}
		m, err := decodeFromRadio(payload)
		if err != nil {
			g.Log.Debug("Meshtastic: unreadable message", "err", err)
			continue
		}
		if m.Rebooted {
			return fmt.Errorf("the radio restarted")
		}
		g.handle(m, nonce)
	}
}

func (g *Gateway) write(conn io.Writer, msg []byte) error {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	_, err := conn.Write(frame(msg))
	return err
}

func (g *Gateway) radioLog(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	g.mu.Lock()
	g.log = append(g.log, line)
	if len(g.log) > logLines {
		g.log = g.log[len(g.log)-logLines:]
	}
	g.mu.Unlock()
}

func (g *Gateway) note(format string, a ...any) {
	g.radioLog("EdgeTAK: " + fmt.Sprintf(format, a...))
}

// ---- from the radio ----

func (g *Gateway) nodeLocked(num uint32) *node {
	n := g.nodes[num]
	if n == nil {
		n = &node{num: num, hops: -1}
		g.nodes[num] = n
	}
	return n
}

func (g *Gateway) handle(m fromRadio, nonce uint32) {
	now := g.now()
	g.mu.Lock()
	switch {
	case m.MyNode != 0:
		g.myNode = m.MyNode
	case m.Firmware != "":
		g.firmware = m.Firmware
	case m.HopLimit != 0:
		g.hopLimit = m.HopLimit
	case m.Channel != nil:
		if m.Channel.Role != 0 {
			g.channels[m.Channel.Index] = *m.Channel
		} else {
			delete(g.channels, m.Channel.Index)
		}
	case m.Node != nil:
		ni := m.Node
		n := g.nodeLocked(ni.Num)
		if ni.HasUser {
			n.long, n.short = ni.User.LongName, ni.User.ShortName
		}
		if ni.Position.Valid {
			n.pos = ni.Position
		}
		if ni.LastHeard != 0 {
			n.lastHeard = time.Unix(int64(ni.LastHeard), 0)
		}
		n.snr, n.viaMQTT = ni.SNR, ni.ViaMQTT
		if ni.HopsAway > 0 || ni.LastHeard != 0 {
			n.hops = int(ni.HopsAway)
		}
	case m.ConfigComplete != 0 && m.ConfigComplete == nonce:
		g.st.Connected, g.st.Error = true, ""
		me := g.nodes[g.myNode]
		name := ""
		if me != nil {
			name = me.name()
		}
		g.mu.Unlock()
		g.Log.Info("Meshtastic: connected to the radio", "node", NodeID(g.myNode), "name", name, "firmware", g.firmware)
		g.note("connected to %s (%s), firmware %s", name, NodeID(g.myNode), g.firmware)
		g.seedMarkers(now)
		return
	case m.Packet != nil:
		g.mu.Unlock()
		g.packet(*m.Packet, now)
		return
	}
	g.mu.Unlock()
}

// seedMarkers puts radios the radio heard lately on the map at once.
func (g *Gateway) seedMarkers(now time.Time) {
	g.mu.Lock()
	set := g.set
	var evs []*cot.Event
	for _, n := range g.nodes {
		if n.num == g.myNode || !n.pos.Valid || now.Sub(n.lastHeard) > nodeStale {
			continue
		}
		if set.ShowNodes {
			if ev := nodeEvent(n, n.lastHeard.Add(nodeStale)); ev != nil {
				evs = append(evs, ev)
			}
		}
	}
	g.mu.Unlock()
	for _, ev := range evs {
		g.ingest(ev)
	}
}

// nodeEvent is a plain radio's marker.
func nodeEvent(n *node, stale time.Time) *cot.Event {
	if !n.pos.Valid {
		return nil
	}
	now := time.Now().UTC()
	ev := newEvent(now, "a-f-G-U-C", NodeID(n.num), "m-g", stale.Sub(now))
	ev.Stale = stale.UTC()
	ev.Lat, ev.Lon = n.pos.Lat, n.pos.Lon
	if n.pos.HasAlt {
		ev.Hae = n.pos.Alt
	}
	if r := n.pos.ErrorRadius(); r > 0 {
		ev.CE = math.Round(r)
	}
	ev.Detail.Contact = &cot.Contact{Callsign: n.name(), Endpoint: "*:-1:stcp"}
	ev.Detail.Group = &cot.Group{Name: "Cyan", Role: "Team Member"}
	ev.Detail.Takv = &cot.Takv{Device: "Meshtastic", Platform: "Meshtastic"}
	remarks := "Meshtastic " + NodeID(n.num)
	if n.short != "" {
		remarks += " (" + n.short + ")"
	}
	ev.Detail.XML = `<uid Droid="` + esc(n.name()) + `"/><remarks>` + esc(remarks) + `</remarks>`
	return ev
}

// pendingDM is a direct message sent, waiting for its acknowledgement.
type pendingDM struct {
	to   string
	sent time.Time
}

func (g *Gateway) packet(p Packet, now time.Time) {
	g.mu.Lock()
	set, me := g.set, g.myNode
	if p.Port == portRouting && p.To == me {
		// An acknowledgement, or why a direct message failed (also from
		// our own radio).
		if dm, ok := g.pending[p.RequestID]; ok && p.RequestID != 0 {
			e := routingError(p.Payload)
			if e == 0 && p.From == me {
				// Our radio has sent it; the recipient's answer is to come.
				g.mu.Unlock()
				return
			}
			delete(g.pending, p.RequestID)
			g.mu.Unlock()
			if e != 0 {
				reason := routingErrors[e]
				if reason == "" {
					reason = "error " + strconv.FormatUint(e, 10)
				}
				g.note("direct message to %s not delivered: %s", dm.to, reason)
			} else {
				g.note("direct message to %s delivered", dm.to)
			}
			return
		}
	}
	if p.From == 0 || p.From == me {
		g.mu.Unlock()
		return
	}
	key := uint64(p.From)<<32 | uint64(p.ID)
	if t, ok := g.seen[key]; ok && p.ID != 0 && now.Sub(t) < seenWindow {
		g.mu.Unlock()
		return // heard twice (relayed, or over MQTT as well)
	}
	if p.ID != 0 {
		g.seen[key] = now
	}
	n := g.nodeLocked(p.From)
	n.lastHeard, n.viaMQTT = now, p.ViaMQTT
	if p.SNR != 0 {
		n.snr = p.SNR
	}
	if p.HopStart > 0 && p.HopStart >= p.HopLimit {
		n.hops = int(p.HopStart - p.HopLimit)
	}
	direct := p.To == me && me != 0
	if !direct && (p.To != Broadcast || int(p.Channel) != set.Channel) {
		g.mu.Unlock()
		return // another channel, or a message for someone else
	}
	var evs []*cot.Event
	switch p.Port {
	case portNodeInfo:
		if u, err := decodeUser(p.Payload); err == nil {
			n.long, n.short = u.LongName, u.ShortName
		}
	case portPosition:
		pos, err := decodePosition(p.Payload)
		if err != nil || !pos.Valid {
			break
		}
		n.pos = pos
		if set.ShowNodes && now.Sub(n.lastTAK) > takRecent {
			evs = append(evs, nodeEvent(n, now.Add(nodeStale)))
		}
	case portText:
		text := strings.TrimSpace(string(p.Payload))
		if text == "" {
			break
		}
		room, roomName := allChatRooms, ""
		if direct && n.replyUID != "" && now.Sub(n.replyAt) < replyWindow {
			room, roomName = n.replyUID, n.replyName // an answer to a server user
		}
		evs = append(evs, chatEvent(now, firstNonEmpty(n.takUID, NodeID(n.num)), firstNonEmpty(n.takCallsign, n.name()), room, roomName,
			strconv.FormatUint(uint64(p.ID), 16), text))
	case portATAK, portATAKv2:
		var m msg
		var err error
		if p.Port == portATAK {
			m, err = decodeV1(p.Payload)
		} else {
			m, err = decodeV2(p.Payload)
		}
		if err != nil {
			g.st.Skipped++
			g.mu.Unlock()
			g.Log.Debug("Meshtastic: unreadable TAK packet", "from", NodeID(p.From), "err", err)
			g.note("from %s: %v", NodeID(p.From), err)
			return
		}
		n.lastTAK = now
		if m.Kind == "pli" && m.UID != "" {
			n.takUID, n.takCallsign = m.UID, m.Callsign
		}
		if ev := m.event(now); ev != nil {
			evs = append(evs, ev)
		} else {
			g.st.Skipped++
		}
	}
	g.mu.Unlock()
	for _, ev := range evs {
		if ev != nil {
			g.ingest(ev)
		}
	}
}

// ingest hands what was heard to EdgeTAK.
func (g *Gateway) ingest(ev *cot.Event) {
	g.mu.Lock()
	tap := g.tap
	g.mu.Unlock()
	if tap == nil {
		return
	}
	// A device also connected to the server reaches it itself.
	if strings.HasPrefix(ev.Type, "a-") {
		for _, c := range g.Router.Clients() {
			if uid, _ := c.Identity(); uid != "" && uid == ev.UID {
				return
			}
		}
	}
	g.Router.Route(tap, ev)
	g.mu.Lock()
	g.st.FromMesh++
	g.mu.Unlock()
}

// ---- to the radio ----

func (g *Gateway) sendLoop(ctx context.Context, tap *router.Client) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tap.Done():
			return
		case ev := <-tap.Queue():
			g.toMesh(ev)
		}
	}
}

// takeLocked spends one of the airtime tokens (positions or chat).
func (g *Gateway) takeLocked(pos bool, now time.Time) bool {
	dt := now.Sub(g.tokensAt).Seconds()
	g.tokensAt = now
	g.posTokens = min(posBurst, g.posTokens+dt*posRate)
	g.chatTokens = min(chatBurst, g.chatTokens+dt*chatRate)
	t := &g.chatTokens
	if pos {
		t = &g.posTokens
	}
	if *t < 1 {
		g.st.Limited++
		return false
	}
	*t--
	return true
}

// meshNodeLocked is the radio a server user's direct message is for.
func (g *Gateway) meshNodeLocked(uid string) *node {
	if num, ok := ParseNodeID(uid); ok {
		if n := g.nodes[num]; n != nil {
			return n
		}
		return g.nodeLocked(num)
	}
	for _, n := range g.nodes {
		if n.takUID == uid {
			return n
		}
	}
	return nil
}

// outgoing is one packet to send.
type outgoing struct {
	to   uint32
	port uint64
	data []byte
}

func (g *Gateway) toMesh(ev *cot.Event) {
	now := g.now()
	if ev.IsStale(now) {
		return
	}
	g.mu.Lock()
	set, conn, me := g.set, g.conn, g.myNode
	v2 := firmwareAtLeast(g.firmware, 2, 8)
	if conn == nil || !g.st.Connected {
		g.mu.Unlock()
		return
	}
	var out []outgoing
	takPort := uint64(portATAK)
	if v2 {
		takPort = portATAKv2
	}
	switch {
	case ev.Type == "b-t-f":
		c, ok := parseGeoChat(ev)
		if !ok || (!set.SendChat && !set.SendText) {
			break
		}
		if dests := ev.Dests(); len(dests) > 0 || c.Room != allChatRooms {
			// A direct message: only to a radio on the mesh, never broadcast.
			uids := []string{c.Room}
			for _, d := range dests {
				uids = append(uids, d.UID)
			}
			var n *node
			for _, u := range uids {
				if n = g.meshNodeLocked(u); n != nil {
					break
				}
			}
			if n == nil || n.num == me || !g.takeLocked(false, now) {
				break
			}
			if now.Sub(n.lastTAK) < takRecent && n.takUID != "" {
				c.Room, c.RoomName = n.takUID, n.takCallsign
				out = append(out, outgoing{n.num, takPort, encodeChat(c, ev.Lat, ev.Lon, v2, now)})
			} else {
				n.replyUID, n.replyName, n.replyAt = c.Sender, c.Callsign, now
				out = append(out, outgoing{n.num, portText, []byte(textLine(c.Callsign, c.Text))})
			}
			break
		}
		if !g.takeLocked(false, now) {
			break
		}
		if set.SendChat {
			out = append(out, outgoing{Broadcast, takPort, encodeChat(c, ev.Lat, ev.Lon, v2, now)})
		}
		if set.SendText {
			out = append(out, outgoing{Broadcast, portText, []byte(textLine(c.Callsign, c.Text))})
		}
	case strings.HasPrefix(ev.Type, "b-a-"):
		if !set.SendAlerts {
			break
		}
		cancel := ev.Type == "b-a-o-can" || strings.Contains(ev.Detail.XML, `cancel="true"`)
		if last, ok := g.lastAlert[ev.UID]; ok && now.Sub(last) < alertEvery && !cancel {
			break
		}
		g.lastAlert[ev.UID] = now
		if v2 {
			if b := encodeEmergency(ev, now); b != nil {
				out = append(out, outgoing{Broadcast, portATAKv2, b})
			}
		}
		if set.SendText || !v2 {
			out = append(out, outgoing{Broadcast, portText, []byte(alertText(ev, cancel))})
		}
	case strings.HasPrefix(ev.Type, "a-") && ev.Callsign() != "":
		if !set.SendPositions || !g.serverDevice(ev.UID) {
			break
		}
		if last, ok := g.lastPos[ev.UID]; ok && now.Sub(last) < time.Duration(set.PositionSeconds)*time.Second {
			break
		}
		if !g.takeLocked(true, now) {
			break
		}
		g.lastPos[ev.UID] = now
		port := uint64(portATAK)
		if v2 {
			port = portATAKv2
		}
		out = append(out, outgoing{Broadcast, port, encodePLI(ev, v2, now)})
	}
	g.pruneLocked(now)
	hop := g.hopLimit
	if hop == 0 {
		hop = 3
	}
	g.mu.Unlock()

	for _, o := range out {
		p := Packet{To: o.to, Channel: uint32(set.Channel), ID: randUint32(), Port: o.port, Payload: o.data, HopLimit: hop,
			WantAck: o.to != Broadcast}
		if p.WantAck {
			g.mu.Lock()
			g.pending[p.ID] = pendingDM{NodeID(o.to), now}
			g.mu.Unlock()
		}
		if err := g.write(conn, toRadioPacket(p)); err != nil {
			g.Log.Debug("Meshtastic: send failed", "err", err)
			return
		}
		g.mu.Lock()
		g.st.ToMesh++
		g.mu.Unlock()
	}
}

// serverDevice reports whether uid is a device connected to EdgeTAK: only
// their positions go to the mesh, not every marker the server knows.
func (g *Gateway) serverDevice(uid string) bool {
	for _, c := range g.Router.Clients() {
		if u, _ := c.Identity(); u == uid {
			return true
		}
	}
	return false
}

func textLine(callsign, text string) string {
	return cutUTF8(callsign+": "+text, 200)
}

func alertText(ev *cot.Event, cancel bool) string {
	who := strings.TrimSuffix(ev.Callsign(), "-Alert")
	if who == "" {
		who = ev.UID
	}
	if cancel {
		return "Emergency cancelled: " + who
	}
	kind := detailAttr(ev, "emergency", "type")
	if kind == "" {
		kind = "Emergency"
	}
	return fmt.Sprintf("%s: %s at %.5f, %.5f", kind, who, ev.Lat, ev.Lon)
}

func (g *Gateway) pruneLocked(now time.Time) {
	for k, t := range g.seen {
		if now.Sub(t) > seenWindow {
			delete(g.seen, k)
		}
	}
	for k, t := range g.lastPos {
		if now.Sub(t) > time.Hour {
			delete(g.lastPos, k)
		}
	}
	for k, t := range g.lastAlert {
		if now.Sub(t) > time.Hour {
			delete(g.lastAlert, k)
		}
	}
	for k, d := range g.pending {
		if now.Sub(d.sent) > 10*time.Minute {
			delete(g.pending, k)
		}
	}
}

// firmwareAtLeast compares a "2.8.1.abc1234" firmware version.
func firmwareAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return false
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}

// Status is the gateway's state for the console.
func (g *Gateway) Status() Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.st
	st.Log = slices.Clone(g.log)
	if st.Log == nil {
		st.Log = []string{}
	}
	st.Channels = []Channel{}
	for _, c := range g.channels {
		st.Channels = append(st.Channels, c)
	}
	slices.SortFunc(st.Channels, func(a, b Channel) int { return a.Index - b.Index })
	if st.Connected {
		r := &RadioView{ID: NodeID(g.myNode), Firmware: g.firmware, HopLimit: g.hopLimit}
		if me := g.nodes[g.myNode]; me != nil {
			r.LongName, r.ShortName = me.long, me.short
		}
		st.Radio = r
		st.Protocol = "TAK v1"
		if firmwareAtLeast(g.firmware, 2, 8) {
			st.Protocol = "TAK v2"
		}
	}
	now := g.now()
	st.Nodes = []NodeView{}
	for _, n := range g.nodes {
		if n.num == g.myNode || n.lastHeard.IsZero() || now.Sub(n.lastHeard) > 24*time.Hour {
			continue
		}
		v := NodeView{ID: NodeID(n.num), LongName: n.long, ShortName: n.short, LastHeard: n.lastHeard, Position: n.pos.Valid,
			SNR: n.snr, Hops: n.hops, ViaMQTT: n.viaMQTT, TAK: now.Sub(n.lastTAK) < takRecent}
		if v.TAK {
			v.Callsign, v.UID = n.takCallsign, n.takUID
		}
		st.Nodes = append(st.Nodes, v)
	}
	slices.SortFunc(st.Nodes, func(a, b NodeView) int { return b.LastHeard.Compare(a.LastHeard) })
	return st
}
