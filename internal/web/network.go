package web

// The Network page: every connected device sorted into the radio networks
// an admin names by address range (or the internet, or other local
// addresses), with the gateways that relay other devices, federation
// partners and the people heard from them, and ping for radios.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/cot"
	"github.com/brandongotak/EdgeTAK/internal/federation"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

const (
	maxRadioNetworks = 50
	maxNetworkRanges = 64
	maxPingTargets   = 256
)

type netGroup struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind"` // "radio", "local", "internet" or "server"
	Ranges []string `json:"ranges,omitempty"`
}

type netDevice struct {
	Key       string    `json:"key"`
	Client    uint64    `json:"client,omitempty"` // connected directly (can be disconnected)
	UID       string    `json:"uid,omitempty"`
	Callsign  string    `json:"callsign,omitempty"`
	User      string    `json:"user,omitempty"`
	IP        string    `json:"ip,omitempty"`
	Transport string    `json:"transport,omitempty"`
	Platform  string    `json:"platform,omitempty"`
	Heard     time.Time `json:"heard"`
	Since     time.Time `json:"since,omitzero"` // connected at
	RTT       *float64  `json:"rtt_ms,omitempty"`
	Lat       *float64  `json:"lat,omitempty"`
	Lon       *float64  `json:"lon,omitempty"`
	Network   string    `json:"network"`
	Gateway   string    `json:"gateway,omitempty"` // the gateway's key, for relayed devices
}

type netGateway struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // "connection", "meshtastic", "mesh" or "extension"
	Network string `json:"network"`
	Device  string `json:"device,omitempty"` // the gateway's own device entry
}

type netFederate struct {
	ID    string                 `json:"id"`
	Name  string                 `json:"name"`
	State string                 `json:"state"`
	Users []federation.HeardUser `json:"users"`
}

type networkView struct {
	Networks  []store.RadioNetwork `json:"networks"`
	Groups    []netGroup           `json:"groups"`
	Devices   []netDevice          `json:"devices"`
	Gateways  []netGateway         `json:"gateways"`
	Federates []netFederate        `json:"federates"`
	RTT       bool                 `json:"rtt"` // round-trip times are measured on this system
}

// radioRanges are the parsed ranges of the radio networks, in order.
type radioRanges []struct {
	id       string
	prefixes []netip.Prefix
}

func parseRanges(nets []store.RadioNetwork) radioRanges {
	var out radioRanges
	for _, n := range nets {
		var ps []netip.Prefix
		for _, r := range n.Ranges {
			if p, ok := parseRange(r); ok {
				ps = append(ps, p)
			}
		}
		out = append(out, struct {
			id       string
			prefixes []netip.Prefix
		}{n.ID, ps})
	}
	return out
}

// parseRange reads a CIDR range or a single address.
func parseRange(s string) (netip.Prefix, bool) {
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

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// classify names the group an address belongs to.
func (rr radioRanges) classify(a netip.Addr) string {
	if !a.IsValid() {
		return "server"
	}
	a = a.Unmap()
	for _, n := range rr {
		for _, p := range n.prefixes {
			if p.Contains(a) {
				return "net:" + n.id
			}
		}
	}
	switch {
	case a.IsLoopback():
		return "server"
	case cgnat.Contains(a): // carrier-grade NAT: a phone on a cellular network
		return "internet"
	case a.IsPrivate() || a.IsLinkLocalUnicast():
		return "local"
	}
	return "internet"
}

// remoteAddr is the address part of host:port.
func remoteAddr(remote string) netip.Addr {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	a, _ := netip.ParseAddr(host)
	return a.Unmap()
}

// endpointAddr is the address in a CoT contact endpoint ("ip:port:proto"),
// when it names one.
func endpointAddr(ev *cot.Event) netip.Addr {
	c := ev.Detail.Contact
	if c == nil || c.Endpoint == "" {
		return netip.Addr{}
	}
	host, _, _ := strings.Cut(c.Endpoint, ":")
	a, err := netip.ParseAddr(host)
	if err != nil || a.IsUnspecified() {
		return netip.Addr{}
	}
	return a.Unmap()
}

func addrString(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

func fillPos(d *netDevice, ev *cot.Event) {
	if ev == nil || (ev.Lat == 0 && ev.Lon == 0) {
		return
	}
	lat, lon := ev.Lat, ev.Lon
	d.Lat, d.Lon = &lat, &lon
	if t := ev.Detail.Takv; t != nil && d.Platform == "" {
		d.Platform = t.Platform
	}
}

func (s *Server) networkView() networkView {
	set := s.Store.Network()
	rr := parseRanges(set.Networks)
	v := networkView{Networks: set.Networks, Devices: []netDevice{}, Gateways: []netGateway{}, Federates: []netFederate{}, RTT: rttMeasured}
	if v.Networks == nil {
		v.Networks = []store.RadioNetwork{}
	}
	used := map[string]bool{}

	for _, c := range s.Router.Clients() {
		uid, cs := c.Identity()
		a := remoteAddr(c.Remote)
		key := fmt.Sprintf("c%d", c.ID)
		d := netDevice{Key: key, Client: c.ID, UID: uid, Callsign: cs, User: c.Username, IP: addrString(a),
			Transport: c.Transport, Heard: c.LastSeen(), Since: c.ConnectedAt, Network: rr.classify(a)}
		if c.RTT != nil {
			if rtt, ok := c.RTT(); ok {
				ms := float64(rtt.Microseconds()) / 1000
				d.RTT = &ms
			}
		}
		fillPos(&d, c.LastSA())
		used[d.Network] = true
		v.Devices = append(v.Devices, d)
		relayed := c.Relayed()
		if len(relayed) == 0 {
			continue
		}
		v.Gateways = append(v.Gateways, netGateway{Key: key, Name: firstOf(cs, c.Username, d.IP), Kind: "connection", Network: d.Network, Device: key})
		for _, r := range relayed {
			rd := netDevice{Key: key + "/" + r.UID, UID: r.UID, Callsign: r.Callsign, IP: addrString(endpointAddr(r.Ev)),
				Heard: r.Heard, Network: d.Network, Gateway: key}
			fillPos(&rd, r.Ev)
			v.Devices = append(v.Devices, rd)
		}
	}

	taps := map[string]bool{}
	for _, td := range s.Router.TapDevices() {
		// What came in over UDP is shown in the network of the address it
		// came from: radio gateways and sensors on a radio network.
		network, ip := "server", addrString(endpointAddr(td.Ev))
		key := fmt.Sprintf("t%d", td.Tap.ID)
		if td.Tap.Transport == "udp" && s.UDPIn != nil {
			if a, ok := s.UDPIn.From(td.Ev.UID); ok {
				network, ip = rr.classify(a), a.String()
				key += "@" + network
			}
		}
		if !taps[key] {
			taps[key] = true
			kind, name := td.Tap.Transport, ""
			switch kind {
			case "meshtastic":
				name = "Meshtastic radio"
			case "mesh":
				name = "ATAK mesh (multicast)"
			case "udp":
				name = "UDP CoT input"
			default:
				kind, name = "extension", strings.TrimPrefix(td.Tap.Username, "extension:")
			}
			v.Gateways = append(v.Gateways, netGateway{Key: key, Name: name, Kind: kind, Network: network})
			used[network] = true
		}
		d := netDevice{Key: key + "/" + td.Ev.UID, UID: td.Ev.UID, Callsign: td.Ev.Callsign(), IP: ip,
			Heard: td.At, Network: network, Gateway: key}
		fillPos(&d, td.Ev)
		v.Devices = append(v.Devices, d)
	}
	slices.SortFunc(v.Devices, func(a, b netDevice) int {
		return strings.Compare(strings.ToLower(firstOf(a.Callsign, a.User, a.IP)), strings.ToLower(firstOf(b.Callsign, b.User, b.IP)))
	})
	slices.SortFunc(v.Gateways, func(a, b netGateway) int { return strings.Compare(a.Key, b.Key) })

	for _, n := range set.Networks {
		v.Groups = append(v.Groups, netGroup{ID: "net:" + n.ID, Name: n.Name, Kind: "radio", Ranges: n.Ranges})
	}
	for _, g := range []netGroup{{ID: "local", Name: "Other local addresses", Kind: "local"},
		{ID: "internet", Name: "Internet & cellular", Kind: "internet"}, {ID: "server", Name: "On this server", Kind: "server"}} {
		if used[g.ID] {
			v.Groups = append(v.Groups, g)
		}
	}
	if v.Groups == nil {
		v.Groups = []netGroup{}
	}

	if s.Federation != nil {
		st := s.Federation.Status()
		heard := s.Federation.Heard()
		for _, f := range s.Store.FederationSettings().Federates {
			if !f.Enabled {
				continue
			}
			users := heard[f.ID]
			if users == nil {
				users = []federation.HeardUser{}
			}
			slices.SortFunc(users, func(a, b federation.HeardUser) int { return b.Heard.Compare(a.Heard) })
			v.Federates = append(v.Federates, netFederate{ID: f.ID, Name: f.Name, State: firstOf(st.Federates[f.ID].State, "disconnected"), Users: users})
		}
	}
	return v
}

func firstOf(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) networkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/network", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.networkView())
	}))
	mux.HandleFunc("PUT /admin/api/network/networks", s.admin(s.putRadioNetworks))
	mux.HandleFunc("POST /admin/api/network/ping", s.admin(s.pingDevices))
}

func (s *Server) putRadioNetworks(w http.ResponseWriter, r *http.Request, id *identity) {
	var req struct {
		Networks []store.RadioNetwork `json:"networks"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	if len(req.Networks) > maxRadioNetworks {
		jsonError(w, http.StatusBadRequest, fmt.Sprintf("at most %d networks", maxRadioNetworks))
		return
	}
	seen := map[string]bool{}
	var out []store.RadioNetwork
	for _, n := range req.Networks {
		n.Name = strings.TrimSpace(n.Name)
		if n.Name == "" || len(n.Name) > 80 {
			jsonError(w, http.StatusBadRequest, "each network needs a name (up to 80 characters)")
			return
		}
		var ranges []string
		for _, x := range n.Ranges {
			x = strings.TrimSpace(x)
			if x == "" {
				continue
			}
			p, ok := parseRange(x)
			if !ok {
				jsonError(w, http.StatusBadRequest, fmt.Sprintf("%s: %q isn't an address or a range such as 10.20.0.0/16", n.Name, x))
				return
			}
			if p.Bits() == p.Addr().BitLen() {
				ranges = append(ranges, p.Addr().String())
			} else {
				ranges = append(ranges, p.String())
			}
		}
		if len(ranges) == 0 {
			jsonError(w, http.StatusBadRequest, n.Name+": add at least one address range")
			return
		}
		if len(ranges) > maxNetworkRanges {
			jsonError(w, http.StatusBadRequest, fmt.Sprintf("%s: at most %d ranges", n.Name, maxNetworkRanges))
			return
		}
		n.Ranges = slices.Compact(ranges)
		if !validNetID(n.ID) || seen[n.ID] {
			n.ID = newNetID()
		}
		seen[n.ID] = true
		out = append(out, n)
	}
	if err := s.Store.SetNetwork(store.NetworkSettings{Networks: out}); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Log.Info("radio networks changed", "admin", id.Username, "networks", len(out))
	writeJSON(w, http.StatusOK, s.networkView())
}

func validNetID(id string) bool {
	if len(id) == 0 || len(id) > 32 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func newNetID() string {
	var b [6]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type pingResult struct {
	MS    *float64 `json:"ms,omitempty"`
	Error string   `json:"error,omitempty"`
}

// pingDevices pings device addresses the Network page shows (and no others).
func (s *Server) pingDevices(w http.ResponseWriter, r *http.Request, _ *identity) {
	var req struct {
		IPs []string `json:"ips"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "bad request")
		return
	}
	known := map[string]bool{}
	for _, d := range s.networkView().Devices {
		if d.IP != "" {
			known[d.IP] = true
		}
	}
	var targets []netip.Addr
	for _, ip := range req.IPs {
		a, err := netip.ParseAddr(ip)
		if err != nil || !known[a.Unmap().String()] {
			continue
		}
		if a = a.Unmap(); !slices.Contains(targets, a) {
			targets = append(targets, a)
		}
	}
	if len(targets) == 0 {
		jsonError(w, http.StatusBadRequest, "no device with that address is on the Network page")
		return
	}
	if len(targets) > maxPingTargets {
		targets = targets[:maxPingTargets]
	}
	results := pingAll(r.Context(), targets, 2*time.Second)
	out := map[string]pingResult{}
	for a, res := range results {
		var pr pingResult
		if res.err != nil {
			pr.Error = res.err.Error()
		} else {
			ms := float64(res.rtt.Microseconds()) / 1000
			pr.MS = &ms
		}
		out[a.String()] = pr
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}
