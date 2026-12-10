package meshtastic

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DefaultPort is the radio's client API port on Wi-Fi or Ethernet.
const DefaultPort = "4403"

// Dial connects to a radio: "tcp" to address (host or host:port), or
// "serial" to the device path (Linux only).
func Dial(ctx context.Context, kind, address string) (io.ReadWriteCloser, error) {
	switch kind {
	case "serial":
		if address == "" {
			return nil, errors.New("choose the radio's USB device")
		}
		return openSerial(address)
	default:
		address = strings.TrimSpace(address)
		if address == "" {
			return nil, errors.New("enter the radio's address")
		}
		if _, _, err := net.SplitHostPort(address); err != nil {
			address = net.JoinHostPort(strings.Trim(address, "[]"), DefaultPort)
		}
		d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		return d.DialContext(ctx, "tcp", address)
	}
}

// SerialDevices lists the USB serial devices a radio may be on, by stable
// name where there is one.
func SerialDevices() []string {
	var out []string
	seen := map[string]bool{}
	byID, _ := filepath.Glob("/dev/serial/by-id/*")
	for _, p := range byID {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			seen[real] = true
		}
		out = append(out, p)
	}
	for _, pat := range []string{"/dev/ttyUSB*", "/dev/ttyACM*"} {
		m, _ := filepath.Glob(pat)
		for _, p := range m {
			if !seen[p] {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}
