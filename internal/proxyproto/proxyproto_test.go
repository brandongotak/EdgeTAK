package proxyproto

import (
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
)

func serve(t *testing.T, trust *atomic.Bool) (*Listener, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := Wrap(ln, trust.Load)
	t.Cleanup(func() { l.Close() })
	return l, ln.Addr().String()
}

// roundTrip connects, sends data, and returns what the server saw: the
// client address and the bytes after any header.
func roundTrip(t *testing.T, l *Listener, addr string, data []byte) (string, string) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.Write(data)
	c.(*net.TCPConn).CloseWrite()
	defer c.Close()
	sc, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	b, _ := io.ReadAll(sc)
	h, _, _ := net.SplitHostPort(sc.RemoteAddr().String())
	return h, string(b)
}

func TestHeader(t *testing.T) {
	var trust atomic.Bool
	trust.Store(true)
	l, addr := serve(t, &trust)
	dst := netip.MustParseAddrPort("127.0.0.1:8443")

	hdr := Header(netip.MustParseAddrPort("203.0.113.7:51000"), dst)
	if ip, rest := roundTrip(t, l, addr, append(hdr, "GET / HTTP/1.1\r\n"...)); ip != "203.0.113.7" || rest != "GET / HTTP/1.1\r\n" {
		t.Errorf("IPv4 header: %s %q", ip, rest)
	}
	hdr = Header(netip.MustParseAddrPort("[2001:db8::9]:51000"), netip.MustParseAddrPort("[::1]:8443"))
	if ip, rest := roundTrip(t, l, addr, append(hdr, 0x16, 0x03)); ip != "2001:db8::9" || rest != "\x16\x03" {
		t.Errorf("IPv6 header: %s %q", ip, rest)
	}
	// No header: passed on untouched, even starting with "\r".
	if ip, rest := roundTrip(t, l, addr, []byte("\r\nhello")); ip != "127.0.0.1" || rest != "\r\nhello" {
		t.Errorf("no header: %s %q", ip, rest)
	}
	// Not trusted (FRP isn't running): the header is just data.
	trust.Store(false)
	hdr = Header(netip.MustParseAddrPort("203.0.113.7:51000"), dst)
	if ip, rest := roundTrip(t, l, addr, append(hdr, 'x')); ip != "127.0.0.1" || rest != string(hdr)+"x" {
		t.Errorf("untrusted: %s %q", ip, rest)
	}
}
