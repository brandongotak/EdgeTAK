package stream

import (
	"net"
	"testing"
	"time"
)

func TestTCPRTT(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4)
		c.Read(buf)
		c.Write([]byte("pong"))
		time.Sleep(time.Second)
	}()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("ping"))
	conn.Read(make([]byte, 4))
	rtt := tcpRTT(conn)
	if rtt == nil {
		t.Fatal("no RTT for a TCP connection")
	}
	if d, ok := rtt(); !ok || d <= 0 || d > time.Second {
		t.Errorf("rtt %v %v", d, ok)
	}
	if tcpRTT(&net.UnixConn{}) != nil {
		t.Error("RTT for a non-TCP connection")
	}
}
