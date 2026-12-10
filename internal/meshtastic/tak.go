package meshtastic

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/brandongotak/EdgeTAK/internal/cot"
)

// TAK traffic on the mesh, as the Meshtastic apps and ATAK plugin send it:
//   - port 72: TAKPacket (v1), positions and GeoChat, from firmware before 2.8;
//   - port 78: [flags][TAKPacketV2], zstd-compressed with a dictionary chosen
//     by the flags byte (0 most things, 1 aircraft), its 4-byte frame magic
//     left off; flags 0xFF is an uncompressed TAKPacketV2.
// Field numbers are from Meshtastic's atak.proto. EdgeTAK reads positions,
// GeoChat and emergencies, and sends them uncompressed (0xFF), which every
// receiver must accept.

//go:embed dict/dict_non_aircraft.zstd
var dictNonAircraft []byte

//go:embed dict/dict_aircraft.zstd
var dictAircraft []byte

const (
	maxWire         = 225  // the most a TAK payload may be on air
	maxDecompressed = 4096 // TAKPacketV2's single-frame cap
	flagsRaw        = 0xff
	flagsFragment   = 0xfe
	flagsRepair     = 0xfd
)

var zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

var (
	decOnce sync.Once
	dec     *zstd.Decoder
	decErr  error
)

func decoder() (*zstd.Decoder, error) {
	decOnce.Do(func() {
		dec, decErr = zstd.NewReader(nil, zstd.WithDecoderDicts(dictNonAircraft, dictAircraft),
			zstd.WithDecoderMaxMemory(1<<20), zstd.WithDecoderConcurrency(1))
	})
	return dec, decErr
}

// msg is a TAK packet, v1 or v2, in the parts EdgeTAK uses.
type msg struct {
	UID, Callsign, DeviceCallsign string
	Type, How                     string
	Team, Role                    string
	Lat, Lon, Hae                 float64
	HasPos                        bool
	Speed, Course                 float64 // m/s, degrees
	HasTrack                      bool
	Battery                       uint32
	StaleSeconds                  uint32
	Version, Device, Platform, OS string
	Remarks                       string

	Kind string // "pli", "chat", "emergency", or "" (something else)

	Text, To, ToCallsign string // chat
	Receipt              bool   // a delivery or read receipt

	EmergencyType      uint64
	Authoring, Cancels string
}

var teams = []string{"", "White", "Yellow", "Orange", "Magenta", "Red", "Maroon", "Purple", "Dark Blue", "Blue", "Cyan",
	"Teal", "Green", "Dark Green", "Brown"}
var roles = []string{"", "Team Member", "Team Lead", "HQ", "Sniper", "Medic", "Forward Observer", "RTO", "K9"}
var hows = []string{"", "h-e", "m-g", "h-g-i-g-o", "m-r", "m-f", "m-p", "m-s"}

func enumName(names []string, n uint64) string {
	if n < uint64(len(names)) {
		return names[n]
	}
	return ""
}

func enumIndex(names []string, s string) uint64 {
	for i, n := range names {
		if i > 0 && strings.EqualFold(n, s) {
			return uint64(i)
		}
	}
	return 0
}

// Emergency types (EmergencyAlert.Type): CoT type and ATAK's name.
var emergencies = map[uint64][2]string{
	1: {"b-a-o-tbl", "911 Alert"},
	2: {"b-a-o-pan", "Ring The Bell"},
	3: {"b-a-o-opn", "In Contact"},
	4: {"b-a-g", "Geo-fence Breached"},
	5: {"b-a-o-c", "Custom"},
	6: {"b-a-o-can", ""},
}

// ---- decoding ----

// decodeV1 reads a TAKPacket (port 72).
func decodeV1(b []byte) (msg, error) {
	var m msg
	compressed := false
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			compressed = n != 0
		case 2: // Contact
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				switch num {
				case 1:
					m.Callsign = string(v)
				case 2:
					m.DeviceCallsign = string(v)
				}
				return nil
			})
		case 3: // Group
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				switch num {
				case 1:
					m.Role = enumName(roles, n)
				case 2:
					m.Team = enumName(teams, n)
				}
				return nil
			})
		case 4: // Status
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				if num == 1 {
					m.Battery = uint32(n)
				}
				return nil
			})
		case 5: // PLI
			m.Kind = "pli"
			var lat, lon int32
			err := walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				switch num {
				case 1:
					lat = int32(uint32(n))
				case 2:
					lon = int32(uint32(n))
				case 3:
					m.Hae = float64(int32Of(n))
				case 4:
					m.Speed, m.HasTrack = float64(n), true
				case 5:
					m.Course, m.HasTrack = float64(n), true
				}
				return nil
			})
			m.Lat, m.Lon, m.HasPos = float64(lat)/1e7, float64(lon)/1e7, true
			return err
		case 6: // GeoChat
			m.Kind = "chat"
			return decodeChat(v, &m)
		}
		return nil
	})
	if err != nil {
		return m, err
	}
	if compressed {
		// Old firmware compressed the strings (unishox2) on air and expanded
		// them for its apps; one still compressed isn't readable here.
		return m, errors.New("a compressed v1 TAK packet")
	}
	m.UID = m.DeviceCallsign
	m.Type, m.How = "a-f-G-U-C", "m-g"
	if m.Kind == "chat" {
		m.Type, m.How = "b-t-f", "h-g-i-g-o"
	}
	return m, nil
}

func decodeChat(b []byte, m *msg) error {
	return walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			m.Text = string(v)
		case 2:
			m.To = string(v)
		case 3:
			m.ToCallsign = string(v)
		case 5:
			m.Receipt = n != 0
		}
		return nil
	})
}

// unwrapV2 turns a port 78 payload into TAKPacketV2 protobuf bytes.
func unwrapV2(b []byte) ([]byte, error) {
	if len(b) < 2 {
		return nil, errors.New("an empty v2 TAK packet")
	}
	switch b[0] {
	case flagsRaw:
		return b[1:], nil
	case flagsFragment, flagsRepair:
		return nil, errors.New("a v2 TAK packet in fragments (not supported yet)")
	}
	if id := b[0] & 0x3f; id > 1 {
		return nil, fmt.Errorf("a v2 TAK packet compressed with dictionary %d, unknown here", id)
	}
	d, err := decoder()
	if err != nil {
		return nil, err
	}
	frame, err := withDictID(b[1:], b[0]&0x3f)
	if err != nil {
		return nil, err
	}
	out, err := d.DecodeAll(frame, nil)
	if err != nil {
		return nil, fmt.Errorf("decompressing a v2 TAK packet: %w", err)
	}
	if len(out) > maxDecompressed {
		return nil, errors.New("a v2 TAK packet larger than allowed")
	}
	return out, nil
}

// withDictID makes a zstd frame of a wire body: the 4-byte magic put back,
// and the dictionary's ID written into the frame header, which the senders
// leave out (the flags byte says which dictionary), so that the decoder
// picks it.
func withDictID(body []byte, id byte) ([]byte, error) {
	if len(body) < 1 {
		return nil, errors.New("a v2 TAK packet with no zstd frame")
	}
	dict := dictNonAircraft
	if id == 1 {
		dict = dictAircraft
	}
	fhd := body[0]
	out := make([]byte, 0, len(zstdMagic)+len(body)+4)
	out = append(out, zstdMagic...)
	if fhd&0x03 != 0 {
		return append(out, body...), nil // it names its dictionary already
	}
	at := 1 // after the window descriptor, which single-segment frames lack
	if fhd&0x20 == 0 {
		at = 2
	}
	if len(body) < at {
		return nil, errors.New("a truncated zstd frame header")
	}
	out = append(out, fhd|0x03)
	out = append(out, body[1:at]...)
	out = append(out, dict[4:8]...) // the dictionary's ID, little-endian
	return append(out, body[at:]...), nil
}

// decodeV2 reads a port 78 payload.
func decodeV2(b []byte) (msg, error) {
	pb, err := unwrapV2(b)
	if err != nil {
		return msg{}, err
	}
	var m msg
	var lat, lon int32
	var typeID uint64
	var typeStr string
	variant := protowire.Number(0)
	err = walk(pb, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			typeID = n
		case 2:
			m.How = enumName(hows, n)
		case 3:
			m.Callsign = string(v)
		case 4:
			m.Team = enumName(teams, n)
		case 5:
			m.Role = enumName(roles, n)
		case 6:
			lat, m.HasPos = int32(uint32(n)), true
		case 7:
			lon, m.HasPos = int32(uint32(n)), true
		case 8:
			m.Hae = float64(protowire.DecodeZigZag(n))
		case 9:
			m.Speed, m.HasTrack = float64(n)/100, true
		case 10:
			m.Course, m.HasTrack = float64(n)/100, true
		case 11:
			m.Battery = uint32(n)
		case 14:
			m.UID = string(v)
		case 15:
			m.DeviceCallsign = string(v)
		case 16:
			m.StaleSeconds = uint32(n)
		case 17:
			m.Version = string(v)
		case 18:
			m.Device = string(v)
		case 19:
			m.Platform = string(v)
		case 20:
			m.OS = string(v)
		case 23:
			typeStr = string(v)
		case 24:
			m.Remarks = string(v)
		case 31:
			variant = num
			return decodeChat(v, &m)
		case 39:
			variant = num
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				switch num {
				case 1:
					m.EmergencyType = n
				case 2:
					m.Authoring = string(v)
				case 3:
					m.Cancels = string(v)
				}
				return nil
			})
		case 32, 33, 34, 35, 36, 37, 38, 40, 41, 42, 44, 45, 46:
			variant = num
		}
		return nil
	})
	if err != nil {
		return m, err
	}
	m.Lat, m.Lon = float64(lat)/1e7, float64(lon)/1e7
	if variant == 31 {
		// In v2, chat.to_callsign carries the sender's callsign (the
		// SDK's senderCallsign), and the recipient's isn't sent.
		m.Callsign, m.ToCallsign = firstNonEmpty(m.ToCallsign, m.Callsign), ""
	}
	m.Type = cotTypes[typeID]
	if typeID == 0 {
		m.Type = typeStr
	}
	switch variant {
	case 0:
		if strings.HasPrefix(m.Type, "a-") {
			m.Kind = "pli" // no payload: a position report
		}
	case 31:
		m.Kind = "chat"
	case 39:
		m.Kind = "emergency"
	}
	return m, nil
}

// ---- to CoT ----

const (
	defaultStale = 15 * time.Minute
	chatStale    = 24 * time.Hour
)

// event is m as a CoT event; nil for what EdgeTAK doesn't carry over.
func (m msg) event(now time.Time) *cot.Event {
	if m.UID == "" {
		return nil
	}
	switch m.Kind {
	case "pli":
		if !m.HasPos || math.Abs(m.Lat) > 90 || math.Abs(m.Lon) > 180 {
			return nil
		}
		stale := defaultStale
		if m.StaleSeconds > 0 {
			stale = time.Duration(m.StaleSeconds) * time.Second
		}
		ev := newEvent(now, m.Type, m.UID, firstNonEmpty(m.How, "m-g"), stale)
		ev.Lat, ev.Lon = m.Lat, m.Lon
		if m.Hae != 0 && m.Hae < 9999999 {
			ev.Hae = m.Hae
		}
		// Through the server, as for devices connected to it: ATAK then
		// sends them direct messages through EdgeTAK, and so the gateway.
		ev.Detail.Contact = &cot.Contact{Callsign: firstNonEmpty(m.Callsign, m.UID), Endpoint: "*:-1:stcp"}
		if m.Team != "" || m.Role != "" {
			ev.Detail.Group = &cot.Group{Name: firstNonEmpty(m.Team, "Cyan"), Role: firstNonEmpty(m.Role, "Team Member")}
		}
		if m.Battery > 0 {
			ev.Detail.Status = &cot.Status{Battery: m.Battery}
		}
		if m.HasTrack {
			ev.Detail.Track = &cot.Track{Speed: m.Speed, Course: m.Course}
		}
		if m.Platform != "" || m.Version != "" {
			ev.Detail.Takv = &cot.Takv{Device: m.Device, Platform: m.Platform, OS: m.OS, Version: m.Version}
		}
		var x strings.Builder
		x.WriteString(`<uid Droid="` + esc(firstNonEmpty(m.Callsign, m.UID)) + `"/>`)
		if m.Remarks != "" {
			x.WriteString(`<remarks>` + esc(m.Remarks) + `</remarks>`)
		}
		ev.Detail.XML = x.String()
		return ev
	case "chat":
		if m.Receipt || m.Text == "" {
			return nil
		}
		sender, room, id := chatUID(m.UID)
		if sender == "" {
			sender = firstNonEmpty(m.DeviceCallsign, m.UID)
		}
		if m.To != "" && m.To != allChatRooms {
			room = m.To
		}
		ev := chatEvent(now, sender, firstNonEmpty(m.Callsign, sender), room, m.ToCallsign, id, m.Text)
		if m.HasPos && (m.Lat != 0 || m.Lon != 0) && math.Abs(m.Lat) <= 90 && math.Abs(m.Lon) <= 180 {
			ev.Lat, ev.Lon = m.Lat, m.Lon
		}
		return ev
	case "emergency":
		e, ok := emergencies[m.EmergencyType]
		if !ok {
			return nil
		}
		ev := newEvent(now, e[0], m.UID, "h-e", 10*time.Minute)
		ev.Lat, ev.Lon = m.Lat, m.Lon
		callsign := firstNonEmpty(m.Callsign, m.UID)
		ev.Detail.Contact = &cot.Contact{Callsign: callsign}
		var x strings.Builder
		if m.Authoring != "" {
			x.WriteString(`<link uid="` + esc(m.Authoring) + `" relation="p-p" type="a-f-G-U-C"/>`)
		}
		if m.EmergencyType == 6 {
			x.WriteString(`<emergency cancel="true">` + esc(strings.TrimSuffix(callsign, "-Alert")) + `</emergency>`)
		} else {
			x.WriteString(`<emergency type="` + e[1] + `">` + esc(strings.TrimSuffix(callsign, "-Alert")) + `</emergency>`)
		}
		ev.Detail.XML = x.String()
		return ev
	}
	return nil
}

const allChatRooms = "All Chat Rooms"

// chatUID splits a GeoChat uid, GeoChat.<sender>.<room>.<message id>. The
// sender is a UID (dots are rare but legal), so the room and id are taken
// from the end.
func chatUID(uid string) (sender, room, id string) {
	rest, ok := strings.CutPrefix(uid, "GeoChat.")
	if !ok {
		return "", allChatRooms, ""
	}
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return rest, allChatRooms, ""
	}
	id, rest = rest[i+1:], rest[:i]
	if strings.HasSuffix(rest, "."+allChatRooms) {
		return strings.TrimSuffix(rest, "."+allChatRooms), allChatRooms, id
	}
	if j := strings.LastIndex(rest, "."); j >= 0 {
		return rest[:j], rest[j+1:], id
	}
	return rest, allChatRooms, id
}

func newEvent(now time.Time, typ, uid, how string, stale time.Duration) *cot.Event {
	now = now.UTC()
	return &cot.Event{UID: uid, Type: typ, How: how, Time: now, Start: now, Stale: now.Add(stale),
		Hae: cot.Unknown, CE: cot.Unknown, LE: cot.Unknown}
}

// chatEvent is a GeoChat message as ATAK sends one: to All Chat Rooms, or
// one-to-one when room is the recipient's UID.
func chatEvent(now time.Time, sender, callsign, room, roomName, msgID, text string) *cot.Event {
	if msgID == "" {
		msgID = strconv.FormatInt(now.UnixNano(), 36)
	}
	if room == "" {
		room = allChatRooms
	}
	ev := newEvent(now, "b-t-f", "GeoChat."+sender+"."+room+"."+msgID, "h-g-i-g-o", chatStale)
	parent, name := "RootContactGroup", firstNonEmpty(roomName, room)
	if room == allChatRooms {
		name = allChatRooms
	}
	ev.Detail.XML = `<__chat parent="` + parent + `" groupOwner="false" messageId="` + esc(msgID) + `" chatroom="` + esc(name) +
		`" id="` + esc(room) + `" senderCallsign="` + esc(callsign) + `">` +
		`<chatgrp uid0="` + esc(sender) + `" uid1="` + esc(room) + `" id="` + esc(room) + `"/></__chat>` +
		`<link uid="` + esc(sender) + `" type="a-f-G-U-C" relation="p-p"/>` +
		`<remarks source="BAO.F.ATAK.` + esc(sender) + `" to="` + esc(room) + `" time="` + now.UTC().Format(cot.TimeLayout) + `">` +
		esc(text) + `</remarks>`
	if room != allChatRooms {
		ev.Detail.XML += `<marti><dest uid="` + esc(room) + `"/></marti>`
	}
	ev.Changed()
	return ev
}

func esc(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---- from CoT ----

// geoChat is what EdgeTAK needs of a GeoChat event.
type geoChat struct {
	Sender, Callsign, Room, RoomName, MsgID, Text string
}

// parseGeoChat reads a b-t-f event's __chat and remarks.
func parseGeoChat(ev *cot.Event) (geoChat, bool) {
	var c geoChat
	if ev.Type != "b-t-f" {
		return c, false
	}
	d := xml.NewDecoder(strings.NewReader("<detail>" + ev.Detail.XML + "</detail>"))
	depth, inRemarks := 0, false
	var text strings.Builder
	found := false
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			get := func(name string) string {
				for _, a := range t.Attr {
					if a.Name.Local == name {
						return a.Value
					}
				}
				return ""
			}
			switch {
			case depth == 2 && t.Name.Local == "__chat":
				found = true
				c.Room, c.RoomName, c.Callsign, c.MsgID = get("id"), get("chatroom"), get("senderCallsign"), get("messageId")
			case depth == 3 && t.Name.Local == "chatgrp" && c.Sender == "":
				c.Sender = get("uid0")
			case depth == 2 && t.Name.Local == "link" && c.Sender == "":
				c.Sender = get("uid")
			case depth == 2 && t.Name.Local == "remarks":
				inRemarks = true
			}
		case xml.EndElement:
			if depth == 2 && t.Name.Local == "remarks" {
				inRemarks = false
			}
			depth--
		case xml.CharData:
			if inRemarks {
				text.Write(t)
			}
		}
	}
	c.Text = strings.TrimSpace(text.String())
	if s, room, id := chatUID(ev.UID); s != "" {
		c.Sender = firstNonEmpty(c.Sender, s)
		c.Room = firstNonEmpty(c.Room, room)
		c.MsgID = firstNonEmpty(c.MsgID, id)
	}
	c.Room = firstNonEmpty(c.Room, allChatRooms)
	return c, found && c.Text != ""
}

// detailAttr finds an attribute of a top-level detail element.
func detailAttr(ev *cot.Event, elem, name string) string {
	d := xml.NewDecoder(strings.NewReader("<detail>" + ev.Detail.XML + "</detail>"))
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return ""
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 && t.Name.Local == elem {
				for _, a := range t.Attr {
					if a.Name.Local == name {
						return a.Value
					}
				}
				return ""
			}
		case xml.EndElement:
			depth--
		}
	}
}

func cotTypeID(typ string) (uint64, string) {
	for id, t := range cotTypes {
		if t == typ {
			return id, ""
		}
	}
	return 0, typ
}

// v2Common writes the fields every TAKPacketV2 carries.
func v2Common(typ, how, callsign, uid string, lat, lon float64, stale uint32) []byte {
	var b []byte
	id, str := cotTypeID(typ)
	b = addVarint(b, 1, id)
	b = addVarint(b, 2, enumIndex(hows, how))
	b = addString(b, 3, callsign)
	b = addFixed32(b, 6, uint32(int32(math.Round(lat*1e7))))
	b = addFixed32(b, 7, uint32(int32(math.Round(lon*1e7))))
	b = addString(b, 14, uid)
	b = addVarint(b, 16, uint64(stale))
	b = addString(b, 23, str)
	return b
}

func staleSeconds(ev *cot.Event, now time.Time) uint32 {
	if ev.Stale.IsZero() {
		return 0
	}
	s := ev.Stale.Sub(now).Seconds()
	return uint32(max(0, min(s, 65535)))
}

// encodePLI is a device's position: a port 78 payload (v2) or a TAKPacket
// for port 72 (v1).
func encodePLI(ev *cot.Event, v2 bool, now time.Time) []byte {
	callsign, team, role := ev.Callsign(), "", ""
	if g := ev.Detail.Group; g != nil {
		team, role = g.Name, g.Role
	}
	var battery uint32
	if ev.Detail.Status != nil {
		battery = ev.Detail.Status.Battery
	}
	hae := ev.Hae
	if hae >= cot.Unknown || math.IsNaN(hae) {
		hae = 0
	}
	if !v2 {
		var contact, group, status, pli []byte
		contact = addString(contact, 1, callsign)
		contact = addString(contact, 2, ev.UID)
		group = addVarint(group, 1, enumIndex(roles, role))
		group = addVarint(group, 2, enumIndex(teams, team))
		status = addVarint(status, 1, uint64(battery))
		pli = addFixed32(pli, 1, uint32(int32(math.Round(ev.Lat*1e7))))
		pli = addFixed32(pli, 2, uint32(int32(math.Round(ev.Lon*1e7))))
		pli = addVarint(pli, 3, uint64(int64(math.Round(hae))))
		if t := ev.Detail.Track; t != nil {
			pli = addVarint(pli, 4, uint64(max(0, t.Speed)))
			pli = addVarint(pli, 5, uint64(max(0, t.Course)))
		}
		var b []byte
		b = addBytes(b, 2, contact)
		b = addBytes(b, 3, group)
		b = addBytes(b, 4, status)
		b = addBytes(b, 5, pli)
		return b
	}
	b := v2Common(ev.Type, ev.How, callsign, ev.UID, ev.Lat, ev.Lon, staleSeconds(ev, now))
	b = addVarint(b, 4, enumIndex(teams, team))
	b = addVarint(b, 5, enumIndex(roles, role))
	b = addSint(b, 8, int64(math.Round(hae)))
	if t := ev.Detail.Track; t != nil {
		b = addVarint(b, 9, uint64(max(0, t.Speed*100)))
		b = addVarint(b, 10, uint64(max(0, min(t.Course, 360)*100)))
	}
	b = addVarint(b, 11, uint64(battery))
	b = addString(b, 15, ev.UID)
	return append([]byte{flagsRaw}, b...)
}

// encodeChat is a GeoChat message, cut to fit one LoRa frame.
func encodeChat(c geoChat, lat, lon float64, v2 bool, now time.Time) []byte {
	text := c.Text
	for {
		var chat []byte
		chat = addString(chat, 1, text)
		if c.Room != allChatRooms {
			chat = addString(chat, 2, c.Room)
		}
		if v2 {
			chat = addString(chat, 3, c.Callsign) // v2: the sender's callsign
		} else if c.Room != allChatRooms {
			chat = addString(chat, 3, c.RoomName) // v1: the recipient's
		}
		var b []byte
		if v2 {
			uid := "GeoChat." + c.Sender + "." + c.Room + "." + c.MsgID
			b = v2Common("b-t-f", "h-g-i-g-o", c.Callsign, uid, lat, lon, 0)
			b = addString(b, 15, c.Sender)
			b = addBytes(b, 31, chat)
			b = append([]byte{flagsRaw}, b...)
		} else {
			var contact []byte
			contact = addString(contact, 1, c.Callsign)
			contact = addString(contact, 2, c.Sender)
			b = addBytes(b, 2, contact)
			b = addBytes(b, 6, chat)
		}
		if len(b) <= maxWire || len(text) == 0 {
			return b
		}
		text = cutUTF8(text, len(text)-(len(b)-maxWire)-1)
	}
}

// cutUTF8 shortens s to at most n bytes without splitting a character,
// marking the cut.
func cutUTF8(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	n = max(0, n-len("…"))
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func utf8Start(b byte) bool { return b&0xc0 != 0x80 }

// encodeEmergency is an emergency alert (v2 only).
func encodeEmergency(ev *cot.Event, now time.Time) []byte {
	var typ uint64
	for n, e := range emergencies {
		if e[0] == ev.Type {
			typ = n
		}
	}
	if typ == 0 {
		return nil
	}
	if strings.Contains(ev.Detail.XML, `cancel="true"`) {
		typ = 6
	}
	var em []byte
	em = addVarint(em, 1, typ)
	em = addString(em, 2, detailAttr(ev, "link", "uid"))
	b := v2Common(ev.Type, ev.How, ev.Callsign(), ev.UID, ev.Lat, ev.Lon, staleSeconds(ev, now))
	b = addBytes(b, 39, em)
	return append([]byte{flagsRaw}, b...)
}
