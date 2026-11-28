//go:build integration

package probe_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
)

// freshClone creates a clone of the small test template and returns a config pointing at it.
func freshClone(t *testing.T, name string) *pgx.ConnConfig {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	name = clone.Prefix + name
	if _, err := clone.CreateFromTemplate(ctx, admin, golden.TestTemplate, name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := clone.Drop(ctx, admin, name); err != nil {
			t.Errorf("drop: %v", err)
		}
		_ = admin.Close(ctx)
	})
	cfg := admin.Config().Copy()
	cfg.Database = name
	return cfg
}

func targets() []probe.Target {
	return []probe.Target{
		{Kind: probe.Read, Table: "customer_interactions", Key: golden.SentinelID},
		{Kind: probe.Write, Table: "customer_interactions", Key: golden.SentinelID, Column: "kind"},
	}
}

func holdLock(t *testing.T, cfg *pgx.ConnConfig, mode string, hold time.Duration) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE customer_interactions IN "+mode+" MODE"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(hold) // the hold itself is the stimulus
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func byKind(series []probe.Series, k probe.Kind) probe.Stats {
	for _, s := range series {
		if s.Target.Kind == k {
			return probe.Summarize(s.Samples, probe.DefaultInterval)
		}
	}
	return probe.Stats{}
}

func TestShareLockStallsWritesNotReads(t *testing.T) {
	cfg := freshClone(t, "it_probe_share")
	r, err := probe.Start(context.Background(), cfg, targets(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	holdLock(t, cfg, "SHARE", 600*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	series := r.Stop()

	w, rd := byKind(series, probe.Write), byKind(series, probe.Read)
	t.Logf("write %+v", w)
	t.Logf("read  max=%v p95=%v n=%d", rd.MaxStall, rd.P95, rd.Count)
	if w.MaxStall < 500*time.Millisecond {
		t.Fatalf("write stall %v, want >= 500ms under SHARE lock", w.MaxStall)
	}
	if rd.MaxStall > 200*time.Millisecond {
		t.Fatalf("read stall %v, want small under SHARE lock", rd.MaxStall)
	}
	if rd.Count < 50 {
		t.Fatalf("read probe took only %d samples in ~1s at 10ms", rd.Count)
	}
	if w.Errors != 0 || rd.Errors != 0 {
		t.Fatalf("unexpected probe errors: write=%d read=%d", w.Errors, rd.Errors)
	}
}

func TestStatementTimeoutIsLowerBoundAndError(t *testing.T) {
	cfg := freshClone(t, "it_probe_timeout")
	r, err := probe.Start(context.Background(), cfg, targets(), 0, 150*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	holdLock(t, cfg, "ACCESS EXCLUSIVE", 500*time.Millisecond)
	released := time.Now()
	time.Sleep(200 * time.Millisecond)
	series := r.Stop()
	for _, k := range []probe.Kind{probe.Read, probe.Write} {
		st := byKind(series, k)
		if !st.LowerBound || st.Errors == 0 {
			t.Fatalf("%s: want lower_bound and recorded errors, got %+v", k, st)
		}
		if st.Complete() {
			t.Fatalf("%s: a timed-out series must not be complete", k)
		}
	}
	// After the lock is released, every probe (in particular the write probe,
	// whose transaction was aborted by the timeout) must succeed again.
	for _, s := range series {
		ok := false
		for _, smp := range s.Samples {
			if smp.StartedAt.After(released) && smp.Err == nil {
				ok = true
				break
			}
		}
		if !ok {
			t.Fatalf("%s: no successful sample after the lock was released", s.Target)
		}
	}
}

func TestMissingSentinelFailsStart(t *testing.T) {
	cfg := freshClone(t, "it_probe_nosentinel")
	_, err := probe.Start(context.Background(), cfg, []probe.Target{{Kind: probe.Write, Table: "customer_interactions", Key: -42, Column: "kind"}}, 0, 0)
	if err == nil {
		t.Fatal("start must fail when the sentinel row is missing")
	}
}
