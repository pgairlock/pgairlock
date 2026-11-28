//go:build integration

package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

// Scenario tests run the real spike scenarios on fresh clones of the small
// test template (100k rows) and assert the separations the spike reports.

const itBaseline, itTail = 300 * time.Millisecond, 300 * time.Millisecond

func scenarioByID(t *testing.T, id string) scenario {
	t.Helper()
	for _, s := range scenarios {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no scenario %s", id)
	return scenario{}
}

func adminConn(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx := context.Background()
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(ctx) })
	if err := golden.EnsureTestTemplate(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := clone.CleanupStale(ctx, a, clone.Prefix+"it_spike_"); err != nil {
		t.Fatal(err)
	}
	return a
}

func runScenario(t *testing.T, a *pgx.Conn, id string, hold time.Duration) RunResult {
	t.Helper()
	rep := Report{}
	rr, _ := runOne(context.Background(), a, golden.TestTemplate, clone.Prefix+"it_spike_", scenarioByID(t, id), 1, env{hold: hold}, itBaseline, itTail, &rep)
	t.Logf("%s: %s", id, oneLine(rr))
	if !rr.Complete {
		t.Fatalf("%s: incomplete run: %v", id, rr.Issues)
	}
	return rr
}

func probeMax(t *testing.T, rr RunResult, name string) float64 {
	t.Helper()
	for _, p := range rr.Probes {
		if p.Probe == name {
			return p.MaxStallMs
		}
	}
	t.Fatalf("%s: probe %s missing", rr.Scenario, name)
	return 0
}

func ddl(t *testing.T, rr RunResult) Step {
	t.Helper()
	if len(rr.Steps) == 0 {
		t.Fatalf("%s: no steps", rr.Scenario)
	}
	return rr.Steps[len(rr.Steps)-1]
}

// S1 blocks writes for about the whole index build; S2 (CONCURRENTLY, outside
// any transaction) does not.
func TestScenarioS1VsS2WriteStall(t *testing.T) {
	a := adminConn(t)
	s1 := runScenario(t, a, "S1", 0)
	s2 := runScenario(t, a, "S2", 0)

	st1, st2 := ddl(t, s1), ddl(t, s2)
	if st1.Error != "" {
		t.Fatalf("S1 failed: %s", st1.Error)
	}
	// CONCURRENTLY inside a transaction block fails with 25001; it must succeed here.
	if st2.Error != "" {
		t.Fatalf("S2 must run CREATE INDEX CONCURRENTLY outside a transaction, got %s %s", st2.SQLState, st2.Error)
	}
	w1, w2 := probeMax(t, s1, "write:customer_interactions"), probeMax(t, s2, "write:customer_interactions")
	// The write probe is queued behind the build for nearly all of it (minus at most one probe interval).
	if w1 < st1.DurationMs*0.5 {
		t.Errorf("S1 write stall %.1f ms is not tracking the %.1f ms index build", w1, st1.DurationMs)
	}
	if w2 > st2.DurationMs*0.5 {
		t.Errorf("S2 write stall %.1f ms tracks the %.1f ms concurrent build: writes were blocked", w2, st2.DurationMs)
	}
	if w1 < 3*w2 {
		t.Errorf("S1 write stall %.1f ms not clearly above S2 %.1f ms", w1, w2)
	}
	// SHARE does not block reads.
	if r1 := probeMax(t, s1, "read:customer_interactions"); r1 > st1.DurationMs*0.5 {
		t.Errorf("S1 read stall %.1f ms: reads must not wait for a SHARE lock", r1)
	}
}

// S3: a queued ACCESS EXCLUSIVE stalls reads and writes for the hold. S4: the
// same DDL with lock_timeout fails with 55P03 within the timeout and stalls are bounded by it.
func TestScenarioS3VsS4Convoy(t *testing.T) {
	a := adminConn(t)
	const hold = time.Second
	s3 := runScenario(t, a, "S3", hold)
	s4 := runScenario(t, a, "S4", hold)

	for _, rr := range []RunResult{s3, s4} {
		if rr.Sync == nil || !rr.Sync.LockWaitObserved {
			t.Fatalf("%s: the migration was never observed waiting on a lock (sync=%+v): conflict did not materialize", rr.Scenario, rr.Sync)
		}
	}
	if st := ddl(t, s3); st.Error != "" {
		t.Fatalf("S3 DDL failed: %s", st.Error)
	}
	for _, p := range []string{"read:customer_interactions", "write:customer_interactions"} {
		if v := probeMax(t, s3, p); v < 0.8*float64(hold.Milliseconds()) {
			t.Errorf("S3 %s stall %.1f ms, want about the %v hold", p, v, hold)
		}
	}

	st4 := ddl(t, s4)
	if st4.SQLState != "55P03" {
		t.Fatalf("S4 DDL: sqlstate %q (%s), want 55P03 lock_not_available", st4.SQLState, st4.Error)
	}
	const lockTimeoutMs, slackMs = 100, 100
	if st4.DurationMs > lockTimeoutMs+slackMs {
		t.Errorf("S4 DDL took %.1f ms, want within lock_timeout %d ms (+%d ms slack)", st4.DurationMs, lockTimeoutMs, slackMs)
	}
	for _, p := range []string{"read:customer_interactions", "write:customer_interactions"} {
		if v := probeMax(t, s4, p); v > lockTimeoutMs+slackMs {
			t.Errorf("S4 %s stall %.1f ms, want bounded by lock_timeout %d ms (+%d ms slack)", p, v, lockTimeoutMs, slackMs)
		}
	}
}
