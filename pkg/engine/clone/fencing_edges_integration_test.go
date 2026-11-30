//go:build integration

package clone

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestTwoWaitersDoNotFenceSuccessor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a := adminConn(t)
	cfg := testConfig(t, "old")
	old, err := Acquire(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Release()
	if _, err := a.Exec(ctx, "UPDATE pgairlock_clone_leases SET expires_at = now() - interval '1 second' WHERE server=$1", cfg.Server); err != nil {
		t.Fatal(err)
	}
	paused, resume := make(chan struct{}), make(chan struct{})
	cfg2 := cfg
	cfg2.Holder = "delayed"
	cfg2.Hooks.AfterStaleRead = func() { close(paused); <-resume }
	waiter := &Lease{cfg: cfg2}
	done := make(chan error, 1)
	go func() { done <- waiter.fenceStaleHolder(ctx, a) }()
	<-paused
	old.closeConns()
	cfg3 := cfg
	cfg3.Holder = "winner"
	winner, err := Acquire(ctx, cfg3)
	if err != nil {
		close(resume)
		t.Fatal(err)
	}
	defer winner.Release()
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if winner.Token() <= old.Token() {
		t.Fatal("non-monotonic fencing token")
	}
	if err := winner.Step(ctx, func(context.Context, *pgx.Conn) error { return nil }); err != nil {
		t.Fatalf("delayed waiter fenced successor: %v", err)
	}
	if err := old.Step(ctx, func(context.Context, *pgx.Conn) error { t.Error("stale step executed"); return nil }); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale step = %v", err)
	}
	winner.Release()
	cfg2.Hooks = Hooks{}
	last, err := Acquire(ctx, cfg2)
	if err != nil {
		t.Fatal(err)
	}
	defer last.Release()
	if last.Token() <= winner.Token() {
		t.Fatal("second waiter token did not increase")
	}
}
