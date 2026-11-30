//go:build integration

package clone

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPendingCleanupHeartbeats(t *testing.T) {
	ctx := context.Background()
	a := adminConn(t)
	template := ensureTinyTemplate(t, a)
	cfg := testConfig(t, "pending-old")
	l, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	name := cloneName(t, "pending_beat")
	if _, err := l.CreateClone(ctx, template, name); err != nil {
		l.Release()
		t.Fatal(err)
	}
	l.Release() // no explicit Drop: the next acquisition must recover it
	cleanupDB(t, a, name)
	cfg.Holder = "pending-new"
	var beats atomic.Int64
	cfg.Hooks.BeforeHeartbeat = func() { beats.Add(1) }
	cfg.Hooks.AfterTakeoverUpdate = func(pending string) error {
		if pending != name {
			t.Errorf("pending = %q", pending)
		}
		time.Sleep(2 * cfg.TTL)
		return nil
	}
	next, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Release()
	if beats.Load() < 2 {
		t.Error("pending cleanup did not heartbeat")
	}
	if err := next.Step(ctx, func(context.Context, *pgx.Conn) error { return nil }); err != nil {
		t.Fatalf("cleanup expired its own lease: %v", err)
	}
	if dbExists(t, a, name) {
		t.Fatal("Release without Drop was not recovered")
	}
}

func TestStepPanicStopsHeartbeatsAndUnlocks(t *testing.T) {
	ctx := context.Background()
	a := adminConn(t)
	cfg := testConfig(t, "panic-step")
	var beats atomic.Int64
	cfg.Hooks.BeforeHeartbeat = func() { beats.Add(1) }
	l, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic swallowed")
			}
		}()
		_ = l.Step(ctx, func(context.Context, *pgx.Conn) error { panic("step failed") })
	}()
	time.Sleep(cfg.TTL)
	if beats.Load() != 0 {
		t.Error("heartbeat goroutine survived panic")
	}
	if holdsKey(t, a, l.LockPID(), cfg.Key) {
		t.Error("Step panic retained advisory lock")
	}
}

func TestWaitTimeoutBoundsLongTakeoverWait(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t, "timeout-holder")
	cfg.TTL = 10 * time.Second
	l, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	cfg.Holder = "timeout-waiter"
	cfg.TakeoverWait = 2 * time.Second
	cfg.WaitTimeout = 100 * time.Millisecond
	start := time.Now()
	other, err := Acquire(ctx, cfg)
	if other != nil {
		other.Release()
	}
	if !errors.Is(err, ErrLeaseTimeout) {
		t.Fatalf("wait error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 750*time.Millisecond {
		t.Fatalf("WaitTimeout=100ms took %v", elapsed)
	}
}
