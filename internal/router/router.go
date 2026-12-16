// Package router tracks connected stream clients and decides which of them
// receive each CoT event.
package router

import (
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
)

// MissionResolver returns the subscribers of a mission that src (nil for
// server-injected events, sent to groups) may deliver to. Recipients it
// returns bypass the group check because mission membership already
// enforced it.
type MissionResolver func(src *Client, groups []string, mission string) []MissionRecipient

// MissionRecipient is a mission subscriber: a device UID, and the user it
// subscribed as. A client claiming the UID as another user doesn't get the
// mission's traffic.
type MissionRecipient struct {
	UID      string
	Username string
}

// Hook inspects (and may modify) an event before it is routed. Returning
// false drops the event. Hooks are the extension point for plugins. src is
// nil for events injected by the server.
type Hook func(src *Client, ev *cot.Event) bool

// GroupHook is a Hook that is also told the groups the event goes to.
type GroupHook func(src *Client, groups []string, ev *cot.Event) bool

type Router struct {
	log          *slog.Logger
	sendLatestSA bool

	mu       sync.RWMutex
	clients  map[uint64]*Client
	taps     map[uint64]*Client // extensions (see AddTap)
	tapSA    map[string]tapPos  // latest position of each UID a tap sent
	hooks    []GroupHook
	missions MissionResolver
	presence func() *cot.Event // server-originated event every new client receives
	onJoin   []func(*Client)   // called for every new client after presence and replay
	nextID   atomic.Uint64

	// Message counts of clients that have disconnected, so Totals never
	// goes backwards.
	goneIn, goneOut, goneDropped atomic.Uint64
}

// Totals returns the events received from and sent to all clients since
// start, and events dropped because a client could not keep up.
func (r *Router) Totals() (in, out, dropped uint64) {
	in, out, dropped = r.goneIn.Load(), r.goneOut.Load(), r.goneDropped.Load()
	for _, c := range r.Clients() {
		in += c.In.Load()
		out += c.Out.Load()
		dropped += c.Dropped.Load()
	}
	return
}

// OnJoin registers fn to run (in its own goroutine) for each client that
// connects, e.g. to send it per-user events.
func (r *Router) OnJoin(fn func(*Client)) {
	r.mu.Lock()
	r.onJoin = append(r.onJoin, fn)
	r.mu.Unlock()
}

// SetPresence registers a function whose event (if non-nil) is sent to each
// client as it connects, e.g. the server's own contact.
func (r *Router) SetPresence(fn func() *cot.Event) {
	r.mu.Lock()
	r.presence = fn
	r.mu.Unlock()
}

// Broadcast sends a server-originated event to every connected client.
func (r *Router) Broadcast(ev *cot.Event) {
	for _, c := range r.Clients() {
		c.Send(ev)
	}
}

func New(log *slog.Logger, sendLatestSA bool) *Router {
	return &Router{log: log, sendLatestSA: sendLatestSA, clients: map[uint64]*Client{}, taps: map[uint64]*Client{}, tapSA: map[string]tapPos{}}
}

// AddHook registers a hook; hooks run in registration order.
func (r *Router) AddHook(h Hook) {
	r.AddGroupHook(func(src *Client, _ []string, ev *cot.Event) bool { return h(src, ev) })
}

// AddGroupHook registers a GroupHook; it runs in order with the hooks.
func (r *Router) AddGroupHook(h GroupHook) {
	r.mu.Lock()
	r.hooks = append(r.hooks, h)
	r.mu.Unlock()
}

// SetMissionResolver enables delivery of <dest mission="..."/> events.
func (r *Router) SetMissionResolver(fn MissionResolver) {
	r.mu.Lock()
	r.missions = fn
	r.mu.Unlock()
}

// SendTo delivers a server-originated event directly to the connected
// clients with the given UIDs or callsigns, bypassing hooks and groups.
func (r *Router) SendTo(ev *cot.Event, uids, callsigns []string) {
	if len(uids)+len(callsigns) == 0 {
		return
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, c := range r.clients {
		uid, cs := c.Identity()
		if (uid != "" && slices.Contains(uids, uid)) || (cs != "" && slices.Contains(callsigns, cs)) {
			c.Send(ev)
		}
	}
}

// Register adds a connected client and replays the latest SA of visible peers.
func (r *Router) Register(c *Client) {
	c.ID = r.nextID.Add(1)
	c.claim = r.claimUID
	r.mu.Lock()
	r.clients[c.ID] = c
	presence, onJoin := r.presence, r.onJoin
	r.mu.Unlock()
	if presence != nil {
		if ev := presence(); ev != nil {
			c.Send(ev)
		}
	}
	r.replayTo(c)
	for _, fn := range onJoin {
		go fn(c)
	}
	r.log.Info("client connected", "id", c.ID, "remote", c.Remote, "user", c.Username, "transport", c.Transport,
		"groups_in", c.InGroups(), "groups_out", c.OutGroups())
}

// claimUID reports whether c may use uid: no client of another user is
// connected with it.
func (r *Router) claimUID(c *Client, uid string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, o := range r.clients {
		if o == c || o.Username == c.Username {
			continue
		}
		if ouid, _ := o.Identity(); ouid == uid {
			if c.uidWarned.Swap(true) {
				return false // said so already for this connection
			}
			r.log.Warn("client claimed a UID another user is connected with; ignoring its identity",
				"uid", uid, "user", c.Username, "remote", c.Remote, "holder", o.Username)
			return false
		}
	}
	return true
}

// replayTo sends c the latest SA of every peer whose traffic it may see.
func (r *Router) replayTo(c *Client) {
	if !r.sendLatestSA {
		return
	}
	now := time.Now()
	var replay []*cot.Event
	r.mu.RLock()
	for _, o := range r.clients {
		if o == c || !sharesGroup(o.OutGroups(), c.InGroups()) {
			continue
		}
		if sa := o.LastSA(); sa != nil && !sa.IsStale(now) {
			replay = append(replay, sa)
		}
	}
	for _, p := range r.tapSA {
		if p.tap != c && sharesGroup(p.groupsNow(), c.InGroups()) && !p.ev.IsStale(now) {
			replay = append(replay, p.ev)
		}
	}
	r.mu.RUnlock()
	for _, sa := range replay {
		c.Send(sa)
	}
}

// SetUserGroups applies new group memberships to username's live
// connections, so changes take effect without reconnecting.
func (r *Router) SetUserGroups(username string, in, out []string) {
	for _, c := range r.Clients() {
		if c.Username == username {
			c.SetGroups(in, out)
			r.log.Info("client groups changed", "id", c.ID, "user", username, "groups_in", in, "groups_out", out)
			r.replayTo(c)
		}
	}
}

func (r *Router) Unregister(c *Client) {
	r.mu.Lock()
	if _, ok := r.clients[c.ID]; ok {
		r.goneIn.Add(c.In.Load())
		r.goneOut.Add(c.Out.Load())
		r.goneDropped.Add(c.Dropped.Load())
	}
	delete(r.clients, c.ID)
	r.mu.Unlock()
	uid, cs := c.Identity()
	r.log.Info("client disconnected", "id", c.ID, "remote", c.Remote, "uid", uid, "callsign", cs,
		"format", c.Format(), "in", c.In.Load(), "out", c.Out.Load(), "dropped", c.Dropped.Load())
}

// Clients returns a snapshot of connected clients ordered by id.
func (r *Router) Clients() []*Client {
	r.mu.RLock()
	out := make([]*Client, 0, len(r.clients))
	for _, c := range r.clients {
		out = append(out, c)
	}
	r.mu.RUnlock()
	slices.SortFunc(out, func(a, b *Client) int { return int(a.ID - b.ID) })
	return out
}

func (r *Router) Client(id uint64) (*Client, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.clients[id]
	return c, ok
}

// Route delivers an event from src to every other client that shares a group
// with it, or only to the addressed clients when the event carries
// <marti><dest uid|callsign|mission/></marti> entries.
func (r *Router) Route(src *Client, ev *cot.Event) {
	r.rememberTapPos(src, nil, ev)
	r.deliver(src, src.OutGroups(), ev)
}

// RouteTo is Route to some of src's out groups (a tap choosing where each
// event goes); groups outside them are ignored.
func (r *Router) RouteTo(src *Client, groups []string, ev *cot.Event) {
	out := src.OutGroups()
	groups = slices.DeleteFunc(slices.Clone(groups), func(g string) bool { return !slices.Contains(out, g) })
	r.rememberTapPos(src, groups, ev)
	r.deliver(src, groups, ev)
}

// Inject delivers a server-originated event to clients in any of groups.
func (r *Router) Inject(ev *cot.Event, groups []string) {
	r.deliver(nil, groups, ev)
}

func (r *Router) deliver(src *Client, groups []string, ev *cot.Event) {
	r.mu.RLock()
	hooks, resolve := r.hooks, r.missions
	r.mu.RUnlock()
	for _, h := range hooks {
		if !h(src, groups, ev) {
			return
		}
	}

	var uids, callsigns []string
	var missionTo []MissionRecipient
	missionDest := false
	for _, d := range ev.Dests() {
		if d.UID != "" {
			uids = append(uids, d.UID)
		}
		if d.Callsign != "" {
			callsigns = append(callsigns, d.Callsign)
		}
		if d.Mission != "" {
			missionDest = true
			if resolve != nil {
				missionTo = append(missionTo, resolve(src, groups, d.Mission)...)
			}
		}
	}
	directed := missionDest || len(uids)+len(callsigns) > 0

	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, c := range r.clients {
		if c == src {
			continue
		}
		if !directed {
			if sharesGroup(groups, c.InGroups()) {
				c.Send(ev)
			}
			continue
		}
		uid, cs := c.Identity()
		switch {
		case uid != "" && slices.ContainsFunc(missionTo, func(m MissionRecipient) bool {
			return m.UID == uid && (m.Username == "" || m.Username == c.Username)
		}):
			c.Send(ev)
		case sharesGroup(groups, c.InGroups()) && (slices.Contains(uids, uid) || slices.Contains(callsigns, cs)):
			c.Send(ev)
		}
	}
	// Taps see all traffic of their groups, addressed or not.
	for _, t := range r.taps {
		if t != src && sharesGroup(groups, t.InGroups()) {
			t.Send(ev)
		}
	}
}

// ---- taps ----

// A tap is an extension's connection to the router. Like a client it
// receives the traffic of its in groups and sends to its out groups, but it
// is not a device: Clients leaves it out. It may send many markers (trackers,
// aircraft), so the latest position of each UID it sends is remembered and
// replayed to devices that connect later, as their own positions are.

type tapPos struct {
	tap    *Client
	ev     *cot.Event
	groups []string // where it was sent (RouteTo); nil: all the tap's out groups
	at     time.Time
}

// groupsNow are the groups a remembered position is replayed in: where it
// was sent, as far as the tap may still send.
func (p tapPos) groupsNow() []string {
	out := p.tap.OutGroups()
	if p.groups == nil {
		return out
	}
	return slices.DeleteFunc(slices.Clone(p.groups), func(g string) bool { return !slices.Contains(out, g) })
}

// reLinkUID finds the item a delete event (t-x-d-d) removes.
var reLinkUID = regexp.MustCompile(`<link\b[^>]*\buid="([^"]+)"`)

const maxTapPositions = 20000

// AddTap connects t.
func (r *Router) AddTap(t *Client) {
	t.ID = r.nextID.Add(1)
	r.mu.Lock()
	r.taps[t.ID] = t
	r.mu.Unlock()
}

// Replay sends c the latest positions it may see, as a newly connected
// client gets them (a tap when it starts reading).
func (r *Router) Replay(c *Client) { r.replayTo(c) }

// RemoveTap disconnects t; the positions it sent are no longer replayed.
func (r *Router) RemoveTap(t *Client) {
	r.mu.Lock()
	delete(r.taps, t.ID)
	for uid, p := range r.tapSA {
		if p.tap == t {
			delete(r.tapSA, uid)
		}
	}
	r.mu.Unlock()
}

// Taps returns the connected taps.
func (r *Router) Taps() []*Client {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Collect(maps.Values(r.taps))
}

func (r *Router) rememberTapPos(src *Client, groups []string, ev *cot.Event) {
	if src == nil {
		return
	}
	isDelete := ev.Type == "t-x-d-d"
	if !isDelete && (ev.UID == "" || !strings.HasPrefix(ev.Type, "a-")) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.taps[src.ID] != src {
		return
	}
	// A delete takes the item off the map in the groups it is sent to; it
	// is no longer replayed there.
	if isDelete {
		m := reLinkUID.FindStringSubmatch(ev.Detail.XML)
		if m == nil {
			return
		}
		p, ok := r.tapSA[m[1]]
		if !ok || p.tap != src {
			return
		}
		if groups == nil {
			delete(r.tapSA, m[1])
			return
		}
		p.groups = slices.DeleteFunc(slices.Clone(p.groupsNow()), func(g string) bool { return slices.Contains(groups, g) })
		if len(p.groups) == 0 {
			delete(r.tapSA, m[1])
		} else {
			r.tapSA[m[1]] = p
		}
		return
	}
	if _, ok := r.tapSA[ev.UID]; !ok && len(r.tapSA) >= maxTapPositions {
		now := time.Now()
		for uid, p := range r.tapSA {
			if p.ev.IsStale(now) {
				delete(r.tapSA, uid)
			}
		}
		if len(r.tapSA) >= maxTapPositions {
			return
		}
	}
	r.tapSA[ev.UID] = tapPos{src, ev, groups, time.Now()}
}

// TapDevice is a device a tap (a mesh gateway) brought in: its latest
// position and when it arrived.
type TapDevice struct {
	Tap *Client
	Ev  *cot.Event
	At  time.Time
}

// TapDevices returns the devices (see IsDevice) the connected taps brought
// in, whose latest position is not stale.
func (r *Router) TapDevices() []TapDevice {
	now := time.Now()
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []TapDevice
	for _, p := range r.tapSA {
		if IsDevice(p.ev) && !p.ev.IsStale(now) {
			out = append(out, TapDevice{p.tap, p.ev, p.at})
		}
	}
	return out
}

// IsDevice reports whether ev is a TAK device's own position report (a
// callsign, plus device info, a contact endpoint or a team), not a marker
// someone placed.
func IsDevice(ev *cot.Event) bool {
	d := ev.Detail
	return strings.HasPrefix(ev.Type, "a-") && d.Contact != nil && d.Contact.Callsign != "" &&
		(d.Takv != nil || d.Contact.Endpoint != "" || d.Group != nil)
}

func sharesGroup(a, b []string) bool {
	for _, g := range a {
		if slices.Contains(b, g) {
			return true
		}
	}
	return false
}

// ---- Client ----

const queueSize = 2048

// Client is one connected streaming endpoint.
type Client struct {
	ID          uint64
	Remote      string
	Transport   string // "tcp" or "tls"
	Username    string // empty for anonymous TCP clients
	CertSerial  string // hex serial of the client certificate (TLS only)
	ConnectedAt time.Time

	In, Out, Dropped atomic.Uint64
	// Protobuf is set once the stream has negotiated TAK protocol v1.
	Protobuf atomic.Bool
	// RTT, when set, reports the connection's current round-trip time as
	// the operating system measures it.
	RTT func() (time.Duration, bool)

	queue  chan *cot.Event
	closed chan struct{}
	once   sync.Once
	close  func()

	mu        sync.RWMutex
	groupsIn  []string // receives traffic sent to these groups
	groupsOut []string // its own traffic goes to these groups
	uid       string
	claim     func(c *Client, uid string) bool // set by Register
	uidWarned atomic.Bool
	callsign  string
	lastSA    *cot.Event
	lastSAAt  time.Time // when lastSA arrived (the device's own clock may be off)
	lastSeen  time.Time
	relayed   map[string]Relayed // other devices' reports it carries, by UID
}

// Relayed is a device whose position reports arrive over another device's
// connection (a radio gateway).
type Relayed struct {
	UID, Callsign string
	Ev            *cot.Event
	Heard         time.Time
}

const (
	maxRelayed    = 1000
	relayedForget = 24 * time.Hour
)

// NewClient creates a client whose Close calls closeFn (typically conn.Close).
func NewClient(remote, transport, username string, in, out []string, closeFn func()) *Client {
	now := time.Now()
	return &Client{
		Remote: remote, Transport: transport, Username: username, groupsIn: in, groupsOut: out,
		ConnectedAt: now, lastSeen: now,
		queue: make(chan *cot.Event, queueSize), closed: make(chan struct{}), close: closeFn,
	}
}

// InGroups returns the groups whose traffic the client receives.
func (c *Client) InGroups() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.groupsIn
}

// OutGroups returns the groups the client's own traffic is delivered to.
func (c *Client) OutGroups() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.groupsOut
}

// SetGroups replaces the client's memberships (see Router.SetUserGroups).
func (c *Client) SetGroups(in, out []string) {
	c.mu.Lock()
	c.groupsIn, c.groupsOut = slices.Clone(in), slices.Clone(out)
	c.mu.Unlock()
}

// Send queues ev without blocking; events are dropped for clients that
// cannot keep up so one slow link never stalls the router.
func (c *Client) Send(ev *cot.Event) {
	// A client falling behind gets fewer big events, so a slow or stalled
	// reader can't hold thousands of large messages in memory (it is cut
	// off after 30 s of not reading).
	if q := len(c.queue); q > 8 {
		if size := ev.Size(); size > 256<<10 || (q > 256 && size > 16<<10) {
			c.Dropped.Add(1)
			return
		}
	}
	select {
	case c.queue <- ev:
	case <-c.closed:
	default:
		c.Dropped.Add(1)
	}
}

// Queue is consumed by the connection's writer.
func (c *Client) Queue() <-chan *cot.Event { return c.queue }

// Done is closed when the client is closed.
func (c *Client) Done() <-chan struct{} { return c.closed }

func (c *Client) Close() {
	c.once.Do(func() {
		close(c.closed)
		if c.close != nil {
			c.close()
		}
	})
}

// Observe updates the client's identity and latest SA from an inbound event.
// The first self-report (an a-* event with a callsign and device info)
// establishes the client's UID.
func (c *Client) Observe(ev *cot.Event) {
	if !strings.HasPrefix(ev.Type, "a-") {
		c.mu.Lock()
		c.lastSeen = time.Now()
		c.mu.Unlock()
		return
	}
	c.mu.RLock()
	unset, claim := c.uid == "", c.claim
	c.mu.RUnlock()
	// A UID another user is connected with can't be taken over: directed
	// and mission traffic for it would go to this client. (Checked without
	// c.mu: the router locks clients while holding its own lock.)
	refused := unset && claim != nil && !claim(c, ev.UID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastSeen = time.Now()
	if c.uid == "" {
		d := ev.Detail
		if refused || d.Contact == nil || d.Contact.Callsign == "" || (d.Takv == nil && d.Contact.Endpoint == "") {
			return
		}
		c.uid = ev.UID
	}
	if ev.UID == c.uid {
		c.callsign = ev.Callsign()
		c.lastSA, c.lastSAAt = ev, time.Now()
		return
	}
	if IsDevice(ev) {
		c.noteRelayed(ev)
	}
}

// noteRelayed remembers another device's report the client carried.
// Called with c.mu held.
func (c *Client) noteRelayed(ev *cot.Event) {
	now := c.lastSeen
	if c.relayed == nil {
		c.relayed = map[string]Relayed{}
	}
	if _, ok := c.relayed[ev.UID]; !ok && len(c.relayed) >= maxRelayed {
		for uid, d := range c.relayed {
			if now.Sub(d.Heard) > relayedForget {
				delete(c.relayed, uid)
			}
		}
		if len(c.relayed) >= maxRelayed {
			return
		}
	}
	c.relayed[ev.UID] = Relayed{ev.UID, ev.Callsign(), ev, now}
}

// Relayed returns the other devices whose reports the client carried in the
// last 24 hours (a client with any is a gateway).
func (c *Client) Relayed() []Relayed {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Relayed, 0, len(c.relayed))
	for _, d := range c.relayed {
		if time.Since(d.Heard) <= relayedForget {
			out = append(out, d)
		}
	}
	return out
}

// Format reports the client's negotiated wire format: "protobuf" or "xml".
func (c *Client) Format() string { return c.wireFormat().String() }

func (c *Client) wireFormat() cot.Format {
	if c.Protobuf.Load() {
		return cot.FormatProto
	}
	return cot.FormatXML
}

func (c *Client) Touch() {
	c.mu.Lock()
	c.lastSeen = time.Now()
	c.mu.Unlock()
}

func (c *Client) Identity() (uid, callsign string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.uid, c.callsign
}

func (c *Client) LastSA() *cot.Event {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSA
}

// LastSAAt is when the client last reported its own position (zero if never).
func (c *Client) LastSAAt() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSAAt
}

func (c *Client) LastSeen() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSeen
}
