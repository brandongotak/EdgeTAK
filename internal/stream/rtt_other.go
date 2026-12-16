//go:build !linux

package stream

import (
	"net"
	"time"
)

// tcpRTT is only available on Linux.
func tcpRTT(net.Conn) func() (time.Duration, bool) { return nil }
