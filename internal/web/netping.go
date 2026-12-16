package web

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// rttMeasured says whether connections report the kernel's round-trip time
// (see stream.tcpRTT).
var rttMeasured = runtime.GOOS == "linux"

type pingReply struct {
	rtt time.Duration
	err error
}

var errNoReply = errors.New("no reply")

// pingAll pings each address once, a few at a time.
func pingAll(ctx context.Context, addrs []netip.Addr, timeout time.Duration) map[netip.Addr]pingReply {
	out := make(map[netip.Addr]pingReply, len(addrs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	for _, a := range addrs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rtt, err := ping(ctx, a, timeout)
			mu.Lock()
			out[a] = pingReply{rtt, err}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// ping sends one ICMP echo request. It needs no privileges: Linux and macOS
// allow unprivileged ICMP sockets (on Linux, for the groups in
// net.ipv4.ping_group_range, everyone on current systems); Windows uses
// its ping command.
func ping(ctx context.Context, a netip.Addr, timeout time.Duration) (time.Duration, error) {
	if runtime.GOOS == "windows" {
		return pingCommand(ctx, a, timeout)
	}
	network, listen, proto := "udp4", "0.0.0.0", 1
	var typ icmp.Type = ipv4.ICMPTypeEcho
	if a.Is6() {
		network, listen, proto, typ = "udp6", "::", 58, ipv6.ICMPTypeEchoRequest
	}
	conn, err := icmp.ListenPacket(network, listen)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return 0, errors.New("this system doesn't allow ping (net.ipv4.ping_group_range)")
		}
		return 0, err
	}
	defer conn.Close()
	seq := int(time.Now().UnixNano() & 0x7fff)
	msg := icmp.Message{Type: typ, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: seq, Data: []byte("EdgeTAK network ping")}}
	b, err := msg.Marshal(nil)
	if err != nil {
		return 0, err
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetDeadline(deadline)
	start := time.Now()
	if _, err := conn.WriteTo(b, &net.UDPAddr{IP: a.AsSlice(), Zone: a.Zone()}); err != nil {
		return 0, err
	}
	buf := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFrom(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return 0, errNoReply
			}
			return 0, err
		}
		m, err := icmp.ParseMessage(proto, buf[:n])
		if err != nil {
			continue
		}
		// The kernel sets the echo ID to the socket's own, so only the
		// sequence number is ours to check.
		if e, ok := m.Body.(*icmp.Echo); ok && e.Seq == seq && (m.Type == ipv4.ICMPTypeEchoReply || m.Type == ipv6.ICMPTypeEchoReply) {
			return time.Since(start), nil
		}
	}
}

var reWinPing = regexp.MustCompile(`[=<](\d+)\s?ms`)

func pingCommand(ctx context.Context, a netip.Addr, timeout time.Duration) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout+2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ping", "-n", "1", "-w", strconv.Itoa(int(timeout.Milliseconds())), a.String())
	out, err := cmd.Output()
	m := reWinPing.FindSubmatch(out)
	if err != nil || m == nil {
		return 0, errNoReply
	}
	ms, _ := strconv.Atoi(string(m[1]))
	return time.Duration(ms) * time.Millisecond, nil
}
