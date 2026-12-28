package supervisor

import (
	"net"
	"testing"
)

func TestSplitHostPortLenient(t *testing.T) {
	host, port := splitHostPortLenient("ams.example.com:443")
	if host != "ams.example.com" || port != 443 {
		t.Fatalf("got %q %d", host, port)
	}
	if _, port := splitHostPortLenient("bad"); port != 0 {
		t.Fatalf("expected 0 for bad addr")
	}
}

func TestProbeTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	if ms := probeTCP("127.0.0.1", addr.Port); ms <= 0 {
		t.Fatalf("expected positive latency, got %d", ms)
	}
	if ms := probeTCP("127.0.0.1", 1); ms != 0 {
		t.Fatalf("expected 0 for closed port, got %d", ms)
	}
}
