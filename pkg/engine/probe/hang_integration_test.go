//go:build integration

package probe

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/lab/golden"
)

// freezer is a TCP proxy that forwards traffic until frozen. While frozen it
// keeps every socket open but forwards nothing, so the client sees a server
// that stops responding (no error, no close).
type freezer struct {
	ln     net.Listener
	target string
	frozen atomic.Bool
	mu     sync.Mutex
	conns  []net.Conn
}

func newFreezer(t *testing.T, target string) *freezer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &freezer{ln: ln, target: target}
	go f.accept()
	t.Cleanup(f.close)
	return f
}

func (f *freezer) port() uint16 { return uint16(f.ln.Addr().(*net.TCPAddr).Port) }

func (f *freezer) accept() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		s, err := net.Dial("tcp", f.target)
		if err != nil {
			_ = c.Close()
			continue
		}
		f.mu.Lock()
		f.conns = append(f.conns, c, s)
		f.mu.Unlock()
		go f.pump(c, s)
		go f.pump(s, c)
	}
}

// pump copies src to dst; data read while frozen is held until unfrozen.
func (f *freezer) pump(src, dst net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		for f.frozen.Load() {
			time.Sleep(2 * time.Millisecond)
		}
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				_ = dst.Close()
			}
			return
		}
	}
}

func (f *freezer) close() {
	f.frozen.Store(false)
	_ = f.ln.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		_ = c.Close()
	}
}

// A server that stops responding becomes error samples (client-side deadline),
// the connection is replaced once the server answers again, and Stop()
// returns within a bound even while the server is still unresponsive.
func TestHungConnectionIsBoundedAndReplaced(t *testing.T) {
	cfg := cloneCfg(t, "it_probe_hang")
	f := newFreezer(t, net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))))
	viaProxy := cfg.Copy()
	viaProxy.Host, viaProxy.Port, viaProxy.Fallbacks = "127.0.0.1", f.port(), nil

	opts := Options{Interval: 10 * time.Millisecond, StatementTimeout: 200 * time.Millisecond,
		ConnectTimeout: 300 * time.Millisecond, ClientMargin: 200 * time.Millisecond}
	r, err := StartWith(context.Background(), viaProxy, []Target{
		{Kind: Read, Table: "customer_interactions", Key: golden.SentinelID},
		{Kind: Write, Table: "customer_interactions", Key: golden.SentinelID, Column: "kind"},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	frozeAt := time.Now()
	f.frozen.Store(true)
	time.Sleep(time.Second)
	f.frozen.Store(false)
	thawedAt := time.Now()
	time.Sleep(700 * time.Millisecond)

	// Freeze again and stop while the server is unresponsive.
	f.frozen.Store(true)
	time.Sleep(150 * time.Millisecond)
	stopStart := time.Now()
	series := r.Stop()
	stopTook := time.Since(stopStart)
	bound := opts.MaxSample() + 200*time.Millisecond
	t.Logf("Stop() with an unresponsive server took %v (bound %v)", stopTook, bound)
	if stopTook > bound {
		t.Fatalf("Stop() took %v with an unresponsive server, want <= %v", stopTook, bound)
	}

	for _, s := range series {
		var hungErr, okAfterThaw bool
		for _, smp := range s.Samples {
			if smp.StartedAt.After(frozeAt) && smp.StartedAt.Before(thawedAt) && smp.Err != nil {
				hungErr = true
				if smp.Duration > opts.MaxSample() {
					t.Errorf("%s: a hung sample took %v, beyond the client deadline", s.Target, smp.Duration)
				}
			}
			if smp.StartedAt.After(thawedAt) && smp.Err == nil {
				okAfterThaw = true
			}
		}
		if !hungErr {
			t.Errorf("%s: no error sample while the server was unresponsive", s.Target)
		}
		if !okAfterThaw {
			t.Errorf("%s: connection not replaced: no successful sample after the server answered again", s.Target)
		}
	}
}
