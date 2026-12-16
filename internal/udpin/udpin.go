// Package udpin is EdgeTAK's UDP CoT input: CoT events sent to a UDP port
// (8087, like TAK Server's "stdudp" input) from sensors, scripts, radio
// gateways and other gear that can't keep a TCP connection. Each datagram is
// one event, as CoT XML or TAK Protocol (0xbf 0x01 0xbf, then a TakMessage).
//
// UDP has no login and its source address can be forged, so the input is
// off until an admin turns it on, can be limited to address ranges, and
// rate-limits each sender. What it receives goes into one group, through a
// router tap that receives nothing back.
package udpin

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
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
	maxSenders  = 500 // senders remembered for the console
	senderRate  = 200 // datagrams a second from one address, at most
	senderBurst = 400
	maxUIDs     = 20000 // as many as the router replays from a tap
)

// Status is what the console shows.
type Status struct {
	Running    bool         `json:"running"`
	Error      string       `json:"error,omitempty"`
	Port       int          `json:"port"`
	Received   uint64       `json:"received"`   // events passed on
	Refused    uint64       `json:"refused"`    // from addresses not allowed
	Unreadable uint64       `json:"unreadable"` // not CoT
	Limited    uint64       `json:"limited"`    // over a sender's rate
	Ignored    uint64       `json:"ignored"`    // stale, control, or a connected device's own
	Senders    []SenderView `json:"senders"`
	Since      time.Time    `json:"since,omitzero"`
}

// SenderView is an address that sent events.
type SenderView struct {
	Addr     string    `json:"addr"`
	Callsign string    `json:"callsign,omitempty"`
	UID      string    `json:"uid,omitempty"`
	Format   string    `json:"format"` // "XML" or "TAK Protocol"
	Events   uint64    `json:"events"`
	Last     time.Time `json:"last"`
}

type sender struct {
	SenderView
	tokens  float64
	tokenAt time.Time
}

// Input is the UDP CoT input.
type Input struct {
	Router    *router.Router
	Log       *slog.Logger
	AnonGroup string
	// Listen opens the socket; nil: a real UDP socket. Tests replace it.
	Listen func(ctx context.Context, addr string) (net.PacketConn, error)
	Now    func() time.Time

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	conn    net.PacketConn
	tap     *router.Client
	allow   []netip.Prefix
	st      Status
	senders map[netip.Addr]*sender
	from    map[string]netip.Addr // uid -> the address its last event came from
}

func (in *Input) now() time.Time {
	if in.Now != nil {
		return in.Now()
	}
	return time.Now()
}

// Start runs the input with set (if enabled) until ctx ends.
func (in *Input) Start(ctx context.Context, set store.UDPInputSettings) {
	in.mu.Lock()
	in.ctx = ctx
	in.mu.Unlock()
	in.Apply(set)
}

// Apply stops the input and starts it again with set.
func (in *Input) Apply(set store.UDPInputSettings) {
	in.stop()
	set = set.Normalized(in.AnonGroup)
	in.mu.Lock()
	parent := in.ctx
	in.st = Status{Port: set.Port}
	in.mu.Unlock()
	if !set.Enabled || parent == nil {
		return
	}
	var allow []netip.Prefix
	for _, a := range set.Allow {
		if p, ok := ParseRange(a); ok {
			allow = append(allow, p)
		}
	}
	ctx, cancel := context.WithCancel(parent)
	listen := in.Listen
	if listen == nil {
		listen = func(ctx context.Context, addr string) (net.PacketConn, error) {
			var lc net.ListenConfig
			return lc.ListenPacket(ctx, "udp", addr)
		}
	}
	conn, err := listen(ctx, ":"+strconv.Itoa(set.Port))
	if err != nil {
		cancel()
		in.mu.Lock()
		in.st.Error = err.Error()
		in.mu.Unlock()
		in.Log.Error("UDP CoT input", "port", set.Port, "err", err)
		return
	}
	tap := router.NewClient("udp", "udp", "udp", []string{}, []string{set.Group}, nil)
	in.mu.Lock()
	in.cancel, in.conn, in.tap, in.allow = cancel, conn, tap, allow
	in.senders = map[netip.Addr]*sender{}
	in.from = map[string]netip.Addr{}
	in.st.Running, in.st.Since = true, in.now()
	in.mu.Unlock()
	in.Router.AddTap(tap)
	in.Log.Info("UDP CoT input on", "port", set.Port, "group", set.Group, "allow", set.Allow)
	go in.drain(ctx, tap)
	go in.read(ctx, conn, tap)
}

func (in *Input) stop() {
	in.mu.Lock()
	cancel, conn, tap := in.cancel, in.conn, in.tap
	in.cancel, in.conn, in.tap = nil, nil, nil
	in.st.Running = false
	in.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	conn.Close()
	in.Router.RemoveTap(tap)
	tap.Close()
}

// drain empties the tap's queue: it is in no group, so nothing should
// arrive, but a full queue must never hold the router up.
func (in *Input) drain(ctx context.Context, tap *router.Client) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tap.Done():
			return
		case <-tap.Queue():
		}
	}
}

func (in *Input) read(ctx context.Context, conn net.PacketConn, tap *router.Client) {
	buf := make([]byte, 65536)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			in.Log.Debug("UDP CoT input read", "err", err)
			continue
		}
		in.handle(tap, buf[:n], from)
	}
}

func addrOf(a net.Addr) netip.Addr {
	if u, ok := a.(*net.UDPAddr); ok {
		ip, _ := netip.AddrFromSlice(u.IP)
		return ip.Unmap()
	}
	if ap, err := netip.ParseAddrPort(a.String()); err == nil {
		return ap.Addr().Unmap()
	}
	return netip.Addr{}
}

func (in *Input) handle(tap *router.Client, data []byte, from net.Addr) {
	now := in.now()
	ip := addrOf(from)
	in.mu.Lock()
	if in.tap != tap {
		in.mu.Unlock()
		return
	}
	if len(in.allow) > 0 && !slices.ContainsFunc(in.allow, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		in.st.Refused++
		in.mu.Unlock()
		return
	}
	snd := in.senders[ip]
	if snd == nil {
		if len(in.senders) >= maxSenders {
			in.forgetOldestLocked()
		}
		snd = &sender{SenderView: SenderView{Addr: ip.String()}, tokens: senderBurst, tokenAt: now}
		in.senders[ip] = snd
	}
	snd.tokens = min(senderBurst, snd.tokens+now.Sub(snd.tokenAt).Seconds()*senderRate)
	snd.tokenAt = now
	if snd.tokens < 1 {
		in.st.Limited++
		in.mu.Unlock()
		return
	}
	snd.tokens--
	snd.Last = now
	in.mu.Unlock()

	ev, proto, err := Decode(data)
	in.mu.Lock()
	defer in.mu.Unlock()
	if err != nil || ev == nil {
		in.st.Unreadable++
		return
	}
	snd.Format = "XML"
	if proto {
		snd.Format = "TAK Protocol"
	}
	if ev.Detail.Contact != nil && ev.Detail.Contact.Callsign != "" && strings.HasPrefix(ev.Type, "a-") {
		snd.UID, snd.Callsign = ev.UID, ev.Detail.Contact.Callsign
	}
	if strings.HasPrefix(ev.Type, "t-x-c") || ev.IsStale(now) || in.connected(ev.UID) {
		in.st.Ignored++
		return
	}
	snd.Events++
	in.st.Received++
	if _, ok := in.from[ev.UID]; !ok && len(in.from) >= maxUIDs {
		for k := range in.from { // forget one
			delete(in.from, k)
			break
		}
	}
	in.from[ev.UID] = ip
	in.Router.Route(tap, ev)
}

// connected reports whether a device connected to the server has uid: it
// reaches the server itself, and a datagram must not stand in for it.
func (in *Input) connected(uid string) bool {
	for _, c := range in.Router.Clients() {
		if u, _ := c.Identity(); u != "" && u == uid {
			return true
		}
	}
	return false
}

func (in *Input) forgetOldestLocked() {
	var oldest netip.Addr
	var at time.Time
	for a, s := range in.senders {
		if at.IsZero() || s.Last.Before(at) {
			oldest, at = a, s.Last
		}
	}
	delete(in.senders, oldest)
}

// From returns the address uid's last event came from.
func (in *Input) From(uid string) (netip.Addr, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	a, ok := in.from[uid]
	return a, ok
}

// Status reports what the input is doing.
func (in *Input) Status() Status {
	in.mu.Lock()
	defer in.mu.Unlock()
	st := in.st
	st.Senders = []SenderView{}
	for _, s := range in.senders {
		if !s.Last.IsZero() {
			st.Senders = append(st.Senders, s.SenderView)
		}
	}
	slices.SortFunc(st.Senders, func(a, b SenderView) int { return b.Last.Compare(a.Last) })
	return st
}

var takProtoHeader = []byte{0xbf, 0x01, 0xbf}

// Decode reads a datagram: CoT XML or TAK Protocol version 1. ev is nil
// for a TakMessage with only control data.
func Decode(b []byte) (ev *cot.Event, proto bool, err error) {
	if bytes.HasPrefix(b, takProtoHeader) {
		ev, _, err = cot.DecodeTakMessage(b[len(takProtoHeader):])
		return ev, true, err
	}
	if len(b) > 0 && b[0] == 0xbf {
		return nil, true, errors.New("TAK Protocol version other than 1")
	}
	b = bytes.TrimSpace(b)
	// Some senders put an XML declaration first.
	if bytes.HasPrefix(b, []byte("<?xml")) {
		if i := bytes.Index(b, []byte("?>")); i >= 0 {
			b = bytes.TrimSpace(b[i+2:])
		}
	}
	ev, err = cot.ParseXML(b)
	return ev, false, err
}

// ParseRange reads a CIDR range or a single address.
func ParseRange(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	return netip.Prefix{}, false
}
