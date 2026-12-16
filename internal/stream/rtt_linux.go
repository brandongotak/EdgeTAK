package stream

import (
	"crypto/tls"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// tcpRTT returns a function reporting conn's smoothed round-trip time as
// the kernel measures it (TCP_INFO), or nil when conn isn't a plain TCP
// connection to the device (behind a proxy the time would be the proxy's).
func tcpRTT(conn net.Conn) func() (time.Duration, bool) {
	if t, ok := conn.(*tls.Conn); ok {
		conn = t.NetConn()
	}
	tc, ok := conn.(*net.TCPConn)
	if !ok {
		return nil
	}
	raw, err := tc.SyscallConn()
	if err != nil {
		return nil
	}
	return func() (time.Duration, bool) {
		var info *unix.TCPInfo
		var gerr error
		if err := raw.Control(func(fd uintptr) {
			info, gerr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		}); err != nil || gerr != nil || info.Rtt == 0 {
			return 0, false
		}
		return time.Duration(info.Rtt) * time.Microsecond, true
	}
}
