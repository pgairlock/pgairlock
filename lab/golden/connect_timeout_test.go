package golden

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

// hungLab accepts TCP connections and never answers (a lab that hangs).
func hungLab(t *testing.T) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-done
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

// Issue #17 (#126 review): ConnectLab bounds the connect itself, so a lab
// that accepts and then hangs cannot block a caller without a deadline.
func TestConnectLab_TimesOutOnHungLab(t *testing.T) {
	port := hungLab(t)
	old := LabConnectTimeout
	LabConnectTimeout = 300 * time.Millisecond
	t.Cleanup(func() { LabConnectTimeout = old })
	dsn := fmt.Sprintf("postgres://postgres:x@127.0.0.1:%d/postgres?sslmode=disable", port)
	start := time.Now()
	c, err := ConnectLab(context.Background(), dsn, int(port))
	if err == nil {
		_ = c.Close(context.Background())
		t.Fatal("connect to a hung lab must fail")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("connect to a hung lab took %v, want about %v", d, LabConnectTimeout)
	}
}
