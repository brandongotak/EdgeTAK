package meshtastic

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"

	"google.golang.org/protobuf/encoding/protowire"
)

// A Meshtastic radio's client API, over TCP (port 4403) or USB serial: each
// message is 0x94 0xC3, a big-endian 16-bit length, then a ToRadio (to the
// radio) or FromRadio (from it) protobuf. Anything between frames is the
// radio's debug output. Only the fields EdgeTAK uses are read and written,
// with their numbers from Meshtastic's mesh.proto.

const (
	start1   = 0x94
	start2   = 0xc3
	maxFrame = 512

	Broadcast = 0xffffffff // MeshPacket.to for everyone on the channel
)

// Port numbers (portnums.proto).
const (
	portText     = 1
	portRouting  = 5
	portPosition = 3
	portNodeInfo = 4
	portATAK     = 72 // TAKPacket (v1)
	portATAKv2   = 78 // TAKPacketV2, zstd-compressed with a dictionary
)

// frameReader reads frames, keeping the text in between (the radio's log).
type frameReader struct {
	r    *bufio.Reader
	text []byte
	Log  func(line string)
}

func newFrameReader(r io.Reader, log func(string)) *frameReader {
	return &frameReader{r: bufio.NewReaderSize(r, 4096), Log: log}
}

func (f *frameReader) logByte(b byte) {
	if b == '\n' || len(f.text) >= 400 {
		if f.Log != nil && len(f.text) > 0 {
			f.Log(string(f.text))
		}
		f.text = f.text[:0]
		return
	}
	if b != '\r' {
		f.text = append(f.text, b)
	}
}

// Next returns the next frame's payload.
func (f *frameReader) Next() ([]byte, error) {
	for {
		b, err := f.r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b != start1 {
			f.logByte(b)
			continue
		}
		b2, err := f.r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b2 != start2 {
			f.logByte(b)
			f.r.UnreadByte()
			continue
		}
		var hdr [2]byte
		if _, err := io.ReadFull(f.r, hdr[:]); err != nil {
			return nil, err
		}
		n := int(hdr[0])<<8 | int(hdr[1])
		if n > maxFrame {
			continue // not a frame after all: look for the next start
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(f.r, buf); err != nil {
			return nil, err
		}
		return buf, nil
	}
}

func frame(payload []byte) []byte {
	out := make([]byte, 0, 4+len(payload))
	return append(append(out, start1, start2, byte(len(payload)>>8), byte(len(payload))), payload...)
}

// ---- protobuf helpers ----

func walk(b []byte, fn func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error) error {
	for len(b) > 0 {
		num, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return protowire.ParseError(l)
		}
		b = b[l:]
		var v []byte
		var n uint64
		switch typ {
		case protowire.VarintType:
			n, l = protowire.ConsumeVarint(b)
		case protowire.Fixed32Type:
			var x uint32
			x, l = protowire.ConsumeFixed32(b)
			n = uint64(x)
		case protowire.Fixed64Type:
			n, l = protowire.ConsumeFixed64(b)
		case protowire.BytesType:
			v, l = protowire.ConsumeBytes(b)
		default:
			l = protowire.ConsumeFieldValue(num, typ, b)
		}
		if l < 0 {
			return protowire.ParseError(l)
		}
		b = b[l:]
		if err := fn(num, typ, v, n); err != nil {
			return err
		}
	}
	return nil
}

func addVarint(b []byte, num protowire.Number, v uint64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendVarint(protowire.AppendTag(b, num, protowire.VarintType), v)
}

func addSint(b []byte, num protowire.Number, v int64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendVarint(protowire.AppendTag(b, num, protowire.VarintType), protowire.EncodeZigZag(v))
}

func addFixed32(b []byte, num protowire.Number, v uint32) []byte {
	return protowire.AppendFixed32(protowire.AppendTag(b, num, protowire.Fixed32Type), v)
}

func addBytes(b []byte, num protowire.Number, v []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, num, protowire.BytesType), v)
}

func addString(b []byte, num protowire.Number, s string) []byte {
	if s == "" {
		return b
	}
	return addBytes(b, num, []byte(s))
}

func addBool(b []byte, num protowire.Number, v bool) []byte {
	if !v {
		return b
	}
	return addVarint(b, num, 1)
}

// int32 fields are varints of the 64-bit two's complement.
func int32Of(n uint64) int32 { return int32(int64(n)) }

// ---- messages ----

// Packet is a MeshPacket with decoded data.
type Packet struct {
	From, To  uint32
	Channel   uint32
	ID        uint32
	Port      uint64
	Payload   []byte
	RequestID uint32 // what a routing reply answers
	RxTime    uint32
	SNR       float32
	HopLimit  uint32
	HopStart  uint32
	ViaMQTT   bool
	WantAck   bool
}

func decodePacket(b []byte) (Packet, bool, error) {
	var p Packet
	decoded := false
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			p.From = uint32(n)
		case 2:
			p.To = uint32(n)
		case 3:
			p.Channel = uint32(n)
		case 4:
			decoded = true
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				switch num {
				case 1:
					p.Port = n
				case 2:
					p.Payload = v
				case 6:
					p.RequestID = uint32(n)
				}
				return nil
			})
		case 6:
			p.ID = uint32(n)
		case 7:
			p.RxTime = uint32(n)
		case 8:
			p.SNR = math.Float32frombits(uint32(n))
		case 9:
			p.HopLimit = uint32(n)
		case 10:
			p.WantAck = n != 0
		case 14:
			p.ViaMQTT = n != 0
		case 15:
			p.HopStart = uint32(n)
		}
		return nil
	})
	return p, decoded, err
}

func encodePacket(p Packet) []byte {
	var data []byte
	data = addVarint(data, 1, p.Port)
	data = addBytes(data, 2, p.Payload)
	var b []byte
	b = addFixed32(b, 2, p.To)
	b = addVarint(b, 3, uint64(p.Channel))
	b = addBytes(b, 4, data)
	b = addFixed32(b, 6, p.ID)
	b = addVarint(b, 9, uint64(p.HopLimit))
	b = addBool(b, 10, p.WantAck)
	return b
}

// toRadioPacket, toRadioConfig and toRadioHeartbeat are ToRadio messages.
func toRadioPacket(p Packet) []byte { return addBytes(nil, 1, encodePacket(p)) }
func toRadioConfig(nonce uint32) []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, 3, protowire.VarintType), uint64(nonce))
}
func toRadioHeartbeat() []byte { return addBytes(nil, 7, nil) }

// Position is the part of a Position message EdgeTAK uses.
type Position struct {
	Lat, Lon  float64
	Valid     bool
	Alt       float64 // metres above sea level
	HasAlt    bool
	Time      uint32
	Precision uint32 // precision_bits: 0 or 32 = exact
	// ground_speed and ground_track are left out: mesh.proto doesn't say
	// their units, and firmwares differ.
}

func decodePosition(b []byte) (Position, error) {
	var p Position
	var lat, lon int32
	var hasLat, hasLon bool
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			lat, hasLat = int32(uint32(n)), true
		case 2:
			lon, hasLon = int32(uint32(n)), true
		case 3:
			p.Alt, p.HasAlt = float64(int32Of(n)), true
		case 4:
			p.Time = uint32(n)
		case 23:
			p.Precision = uint32(n)
		}
		return nil
	})
	p.Lat, p.Lon = float64(lat)/1e7, float64(lon)/1e7
	p.Valid = hasLat && hasLon && (lat != 0 || lon != 0) && p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180
	return p, err
}

// ErrorRadius is roughly how far off a position sent with reduced
// precision can be, in metres (0: exact).
func (p Position) ErrorRadius() float64 {
	if p.Precision == 0 || p.Precision >= 32 {
		return 0
	}
	// The position is rounded to a cell 2^(32-bits) units of 1e-7 degrees.
	return math.Ldexp(1e-7, int(32-p.Precision)) * 111320 / 2
}

// User is a node's identity (User message).
type User struct {
	ID, LongName, ShortName string
	HWModel                 uint64
	Role                    uint64
}

func decodeUser(b []byte) (User, error) {
	var u User
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			u.ID = string(v)
		case 2:
			u.LongName = string(v)
		case 3:
			u.ShortName = string(v)
		case 5:
			u.HWModel = n
		case 7:
			u.Role = n
		}
		return nil
	})
	return u, err
}

// NodeInfo is a node from the radio's node database.
type NodeInfo struct {
	Num       uint32
	User      User
	HasUser   bool
	Position  Position
	SNR       float32
	LastHeard uint32
	HopsAway  uint32
	ViaMQTT   bool
}

func decodeNodeInfo(b []byte) (NodeInfo, error) {
	var ni NodeInfo
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		var err error
		switch num {
		case 1:
			ni.Num = uint32(n)
		case 2:
			ni.User, err = decodeUser(v)
			ni.HasUser = true
		case 3:
			ni.Position, err = decodePosition(v)
		case 4:
			ni.SNR = math.Float32frombits(uint32(n))
		case 5:
			ni.LastHeard = uint32(n)
		case 8:
			ni.ViaMQTT = n != 0
		case 9:
			ni.HopsAway = uint32(n)
		}
		return err
	})
	return ni, err
}

// Channel is one of the radio's channels.
type Channel struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Role  int    `json:"role"` // 0 disabled, 1 primary, 2 secondary
}

func decodeChannel(b []byte) (Channel, error) {
	var c Channel
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 1:
			c.Index = int(int32Of(n))
		case 2:
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				if num == 3 {
					c.Name = string(v)
				}
				return nil
			})
		case 3:
			c.Role = int(n)
		}
		return nil
	})
	return c, err
}

// fromRadio is what one FromRadio message carries.
type fromRadio struct {
	Packet         *Packet
	MyNode         uint32
	Node           *NodeInfo
	ConfigComplete uint32
	Channel        *Channel
	Firmware       string
	Rebooted       bool
	HopLimit       uint32 // the radio's lora.hop_limit (0: not in this message)
}

func decodeFromRadio(b []byte) (fromRadio, error) {
	var fr fromRadio
	err := walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		switch num {
		case 2:
			p, decoded, err := decodePacket(v)
			if err != nil {
				return err
			}
			if decoded { // encrypted packets for channels the radio has no key for are skipped
				fr.Packet = &p
			}
		case 3:
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				if num == 1 {
					fr.MyNode = uint32(n)
				}
				return nil
			})
		case 4:
			ni, err := decodeNodeInfo(v)
			if err != nil {
				return err
			}
			fr.Node = &ni
		case 5: // Config: lora (6) hop_limit (8)
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				if num != 6 {
					return nil
				}
				return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
					if num == 8 {
						fr.HopLimit = uint32(n)
					}
					return nil
				})
			})
		case 7:
			fr.ConfigComplete = uint32(n)
		case 8:
			fr.Rebooted = n != 0
		case 10:
			c, err := decodeChannel(v)
			if err != nil {
				return err
			}
			fr.Channel = &c
		case 13:
			return walk(v, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
				if num == 1 {
					fr.Firmware = string(v)
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return fr, fmt.Errorf("unreadable message from the radio: %w", err)
	}
	return fr, nil
}

// routingErrors are Routing.Error's values, as the console words them.
var routingErrors = map[uint64]string{
	1: "no route", 2: "refused", 3: "timed out", 4: "no interface", 5: "no answer after retries", 6: "no such channel",
	7: "too large", 8: "no response", 9: "duty cycle limit", 32: "bad request", 33: "not authorized",
	34: "encryption failed", 35: "its public key is unknown (it hasn't sent its node info yet)", 38: "rate limited",
	39: "its public key is unknown",
}

// routingError reads a Routing message's error (0: delivered).
func routingError(b []byte) uint64 {
	var e uint64
	walk(b, func(num protowire.Number, typ protowire.Type, v []byte, n uint64) error {
		if num == 3 {
			e = n
		}
		return nil
	})
	return e
}

// NodeID is how Meshtastic writes a node number: !1a2b3c4d.
func NodeID(num uint32) string { return fmt.Sprintf("!%08x", num) }

// ParseNodeID reads a !1a2b3c4d node ID.
func ParseNodeID(s string) (uint32, bool) {
	if len(s) != 9 || s[0] != '!' {
		return 0, false
	}
	var n uint32
	for _, c := range s[1:] {
		var d byte
		switch {
		case c >= '0' && c <= '9':
			d = byte(c - '0')
		case c >= 'a' && c <= 'f':
			d = byte(c-'a') + 10
		default:
			return 0, false
		}
		n = n<<4 | uint32(d)
	}
	return n, true
}

var errClosed = errors.New("connection closed")
