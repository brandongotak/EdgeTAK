// Package proxyproto reads the PROXY protocol (version 2) header a local
// reverse proxy puts before each connection it forwards, so EdgeTAK sees
// the real client address instead of 127.0.0.1. frpc sends it when EdgeTAK
// runs it (see internal/frp), which lets sign-in lockout, address rules and
// the "only from this machine" checks work for remote-access clients.
//
// The header is only read from loopback connections, and only while Trust
// says so: anything else could claim any address.
package proxyproto

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

// signature starts every version 2 header.
var signature = []byte("\r\n\r\n\x00\r\nQUIT\n")

// headerTimeout is how long a loopback connection may take to send its
// first byte before it is taken as one without a header (a client that
// waits for the server to speak first).
const headerTimeout = 3 * time.Second

// maxHeader bounds the address block (addresses plus TLVs).
const maxHeader = 1024

// Listener wraps a listener. Connections from loopback that start with a
// header (while Trust returns true) report the address in it.
type Listener struct {
	net.Listener
	Trust func() bool

	once  sync.Once
	conns chan accepted
	done  chan struct{}
}

type accepted struct {
	c   net.Conn
	err error
}

// Wrap returns ln reading headers while trust returns true.
func Wrap(ln net.Listener, trust func() bool) *Listener {
	return &Listener{Listener: ln, Trust: trust}
}

func (l *Listener) start() {
	l.once.Do(func() {
		l.conns = make(chan accepted)
		l.done = make(chan struct{})
		go l.loop()
	})
}

// loop accepts and reads headers in the background, so one slow client
// doesn't hold up the others.
func (l *Listener) loop() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			select {
			case l.conns <- accepted{nil, err}:
			case <-l.done:
			}
			return
		}
		if !isLoopback(c.RemoteAddr()) || l.Trust == nil || !l.Trust() {
			select {
			case l.conns <- accepted{c, nil}:
			case <-l.done:
				c.Close()
				return
			}
			continue
		}
		go func() {
			pc, err := readHeader(c)
			if err != nil {
				c.Close()
				return
			}
			select {
			case l.conns <- accepted{pc, nil}:
			case <-l.done:
				c.Close()
			}
		}()
	}
}

// Accept returns the next connection.
func (l *Listener) Accept() (net.Conn, error) {
	l.start()
	select {
	case a := <-l.conns:
		return a.c, a.err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close closes the listener.
func (l *Listener) Close() error {
	l.start()
	select {
	case <-l.done:
	default:
		close(l.done)
	}
	return l.Listener.Close()
}

func isLoopback(a net.Addr) bool {
	ap, err := netip.ParseAddrPort(a.String())
	return err == nil && ap.Addr().Unmap().IsLoopback()
}

// Conn is a connection whose header has been read.
type Conn struct {
	net.Conn
	r      *bufio.Reader
	remote net.Addr // nil: the connection's own
}

func (c *Conn) Read(p []byte) (int, error) { return c.r.Read(p) }

// RemoteAddr is the client's address from the header, if there was one.
func (c *Conn) RemoteAddr() net.Addr {
	if c.remote != nil {
		return c.remote
	}
	return c.Conn.RemoteAddr()
}

// readHeader reads a header if the connection starts with one. A
// connection without one is passed on as it is; a broken header is an
// error.
func readHeader(c net.Conn) (net.Conn, error) {
	br := bufio.NewReaderSize(c, 4096)
	pc := &Conn{Conn: c, r: br}
	c.SetReadDeadline(time.Now().Add(headerTimeout))
	defer c.SetReadDeadline(time.Time{})
	first, err := br.Peek(1)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return pc, nil // the client is waiting for the server
		}
		return nil, err
	}
	if first[0] != signature[0] {
		return pc, nil
	}
	head, err := br.Peek(16)
	if err != nil || !bytes.Equal(head[:12], signature) {
		// Too short to be a header (or not one): ordinary data.
		return pc, nil
	}
	verCmd, fam := head[12], head[13]
	n := int(binary.BigEndian.Uint16(head[14:16]))
	if verCmd>>4 != 2 || n > maxHeader {
		return nil, errors.New("proxyproto: bad header")
	}
	if _, err := br.Discard(16); err != nil {
		return nil, err
	}
	block := make([]byte, n)
	if _, err := io.ReadFull(br, block); err != nil {
		return nil, err
	}
	if verCmd&0x0f == 0 { // LOCAL: the proxy's own connection (health check)
		return pc, nil
	}
	switch fam >> 4 {
	case 1: // IPv4
		if n < 12 {
			return nil, errors.New("proxyproto: short IPv4 header")
		}
		ip := netip.AddrFrom4([4]byte(block[0:4]))
		pc.remote = net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, binary.BigEndian.Uint16(block[8:10])))
	case 2: // IPv6
		if n < 36 {
			return nil, errors.New("proxyproto: short IPv6 header")
		}
		ip := netip.AddrFrom16([16]byte(block[0:16]))
		pc.remote = net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, binary.BigEndian.Uint16(block[32:34])))
	}
	return pc, nil
}

// Header builds a version 2 header for src → dst (tests).
func Header(src, dst netip.AddrPort) []byte {
	var b bytes.Buffer
	b.Write(signature)
	b.WriteByte(0x21)
	if src.Addr().Is4() {
		b.WriteByte(0x11)
		binary.Write(&b, binary.BigEndian, uint16(12))
		s, d := src.Addr().As4(), dst.Addr().As4()
		b.Write(s[:])
		b.Write(d[:])
	} else {
		b.WriteByte(0x21)
		binary.Write(&b, binary.BigEndian, uint16(36))
		s, d := src.Addr().As16(), dst.Addr().As16()
		b.Write(s[:])
		b.Write(d[:])
	}
	binary.Write(&b, binary.BigEndian, src.Port())
	binary.Write(&b, binary.BigEndian, dst.Port())
	return b.Bytes()
}
