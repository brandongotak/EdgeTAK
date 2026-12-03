package stream

import "testing"

func TestConnectionLimits(t *testing.T) {
	s := &Server{MaxConns: 5, MaxPerAddr: 2}
	if !s.admit("203.0.113.1:1000") || !s.admit("203.0.113.1:1001") {
		t.Fatal("first two from one address refused")
	}
	if s.admit("203.0.113.1:1002") {
		t.Error("a third from one address was let in")
	}
	// This machine (an extension, a local tool) isn't limited per address.
	for i := range 3 {
		if !s.admit("127.0.0.1:2000") {
			t.Fatalf("local connection %d refused", i)
		}
	}
	if s.admit("198.51.100.9:1000") {
		t.Error("let in past the total limit")
	}
	s.release("203.0.113.1:1000")
	if !s.admit("198.51.100.9:1000") {
		t.Error("refused after one closed")
	}
}
