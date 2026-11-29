//go:build integration

package probe

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
)

// freezer is a TCP proxy that forwards traffic until frozen. While frozen it
// keeps every socket open but forwards nothing, so the client sees a server
// that stops responding (no error, no close).
type freezer struct {
	ln     net.Listener
	target string
	frozen atomic.Bool
	held   atomic.Int64 // client-to-server chunks currently held while frozen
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
		if n > 0 && f.frozen.Load() {
			f.held.Add(1)
			for f.frozen.Load() {
				time.Sleep(2 * time.Millisecond)
			}
			f.held.Add(-1)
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

// waitFor polls cond until it holds or the limit passes.
func waitFor(t *testing.T, limit time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", limit, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitAll waits until every probe of r has recorded a sample matching ok.
func waitAll(t *testing.T, r *Runner, limit time.Duration, what string, ok func(Sample) bool) {
	t.Helper()
	waitFor(t, limit, what, func() bool {
		for _, p := range r.probes {
			p.mu.Lock()
			found := slices.ContainsFunc(p.samples, ok)
			p.mu.Unlock()
			if !found {
				return false
			}
		}
		return true
	})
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
	hungConnection(t, cloneCfg(t, "it_probe_hang"))
}

// The engine's clone configs cancel on the server (pgcancel.Server, which
// waits up to pgcancel.Grace for the server's answer). A probe built from
// such a config must still keep its exact client deadline.
func TestHungConnectionIsBoundedWithServerCancelConfig(t *testing.T) {
	hungConnection(t, pgcancel.Server(cloneCfg(t, "it_probe_hang_sc")))
}

func hungConnection(t *testing.T, cfg *pgx.ConnConfig) {
	t.Helper()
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
	limit := opts.MaxSample() + time.Second
	waitAll(t, r, limit, "a first successful sample", func(smp Sample) bool { return smp.Err == nil })

	frozeAt := time.Now()
	f.frozen.Store(true)
	waitAll(t, r, limit, "an error sample while frozen", func(smp Sample) bool { return smp.StartedAt.After(frozeAt) && smp.Err != nil })

	f.frozen.Store(false)
	thawedAt := time.Now()
	waitAll(t, r, limit, "a successful sample after thaw", func(smp Sample) bool { return smp.StartedAt.After(thawedAt) && smp.Err == nil })

	// Freeze again and stop while every probe is waiting on the unresponsive server.
	f.held.Store(0)
	f.frozen.Store(true)
	waitFor(t, limit, "both probes blocked on the frozen proxy", func() bool { return f.held.Load() >= 2 })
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
