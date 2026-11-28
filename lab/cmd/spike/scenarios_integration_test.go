//go:build integration

package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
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
	return runScenarioOn(t, a, golden.TestTemplate, id, hold)
}

func runScenarioOn(t *testing.T, a *pgx.Conn, template, id string, hold time.Duration) RunResult {
	t.Helper()
	rep := Report{}
	rr, _ := runOne(context.Background(), a, template, clone.Prefix+"it_spike_", scenarioByID(t, id), 1, env{hold: hold}, itBaseline, itTail, &rep)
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
// any transaction) does not. Runs on the 1M-row scenario template, where a
// plain build blocks writes for several hundred milliseconds, and compares
// against the same run's untouched table and the CONCURRENTLY run instead of
// absolute thresholds.
func TestScenarioS1VsS2WriteStall(t *testing.T) {
	a := adminConn(t)
	if err := golden.EnsureTemplate(context.Background(), a, golden.ScenarioOptions); err != nil {
		t.Fatal(err)
	}
	s1 := runScenarioOn(t, a, golden.ScenarioTemplate, "S1", 0)
	s2 := runScenarioOn(t, a, golden.ScenarioTemplate, "S2", 0)

	st1, st2 := ddl(t, s1), ddl(t, s2)
	if st1.Error != "" {
		t.Fatalf("S1 failed: %s", st1.Error)
	}
	// CONCURRENTLY inside a transaction block fails with 25001; it must succeed here.
	if st2.Error != "" {
		t.Fatalf("S2 must run CREATE INDEX CONCURRENTLY outside a transaction, got %s %s", st2.SQLState, st2.Error)
	}
	w1, w2 := probeMax(t, s1, "write:customer_interactions"), probeMax(t, s2, "write:customer_interactions")
	// Noise floor of the same S1 run: probes on customers, which the index does not touch.
	floor := max(probeMax(t, s1, "read:customers"), probeMax(t, s1, "write:customers"), probeMax(t, s1, "read:customer_interactions"))
	t.Logf("S1 write %.1f ms (build %.1f ms), S1 noise floor %.1f ms, S2 write %.1f ms (build %.1f ms)", w1, st1.DurationMs, floor, w2, st2.DurationMs)
	if w1 < st1.DurationMs*0.8 {
		t.Errorf("S1 write stall %.1f ms is not tracking the %.1f ms index build", w1, st1.DurationMs)
	}
	if w1 < 5*floor {
		t.Errorf("S1 write stall %.1f ms not clearly above the noise floor %.1f ms of the same run", w1, floor)
	}
	if w1 < 5*w2 {
		t.Errorf("S1 write stall %.1f ms not clearly above the CONCURRENTLY run %.1f ms", w1, w2)
	}
	if w2 > st2.DurationMs*0.5 {
		t.Errorf("S2 write stall %.1f ms tracks the %.1f ms concurrent build: writes were blocked", w2, st2.DurationMs)
	}
}

// runSteps surfaces a failing statement as an error (and stops), and the run is incomplete.
func TestRunStepsSurfacesSQLError(t *testing.T) {
	a := adminConn(t)
	bad := scenario{ID: "TBAD", Title: "duplicate column", Expect: Expect{Steps: 2},
		Run: func(ctx context.Context, e env) ([]Step, *Sync, error) {
			return runSteps(ctx, e, "ALTER TABLE customers ADD COLUMN name text", "SELECT 1")
		}}
	rep := Report{}
	rr, _ := runOne(context.Background(), a, golden.TestTemplate, clone.Prefix+"it_spike_", bad, 1, env{}, itBaseline, itTail, &rep)
	if !strings.Contains(rr.Error, "42701") {
		t.Fatalf("run error %q, want the SQL error (42701 duplicate_column) surfaced", rr.Error)
	}
	if len(rr.Steps) != 1 || rr.Complete {
		t.Fatalf("steps=%d complete=%v: must stop at the failing step and be incomplete", len(rr.Steps), rr.Complete)
	}
}

// A clone that cannot be dropped (another session still connected) is a run
// error, makes the run incomplete and makes run() return an error (exit code 1).
func TestDropFailurePropagatesToRunErrorAndExitCode(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	var blocker *pgx.Conn
	var cloneName string
	blocking := scenario{ID: "TBLOCK", Title: "keeps a connection to the clone", Expect: Expect{Steps: 0},
		Run: func(ctx context.Context, e env) ([]Step, *Sync, error) {
			c, err := pgx.ConnectConfig(ctx, e.cfg)
			blocker, cloneName = c, e.cfg.Database
			return nil, nil, err
		}}
	scenarios = append(scenarios, blocking)
	t.Cleanup(func() {
		scenarios = scenarios[:len(scenarios)-1]
		if blocker != nil {
			_ = blocker.Close(ctx)
		}
		if cloneName != "" {
			if err := clone.Drop(ctx, a, cloneName); err != nil {
				t.Errorf("cleanup drop: %v", err)
			}
		}
	})

	out := t.TempDir() + "/r.json"
	err := run(ctx, a, options{template: golden.TestTemplate, runs: 1, only: []string{"TBLOCK"}, baseline: itBaseline, tail: itTail, out: out})
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("run() = %v, want an error so the command exits non-zero", err)
	}
	b, rerr := os.ReadFile(out)
	if rerr != nil {
		t.Fatal(rerr)
	}
	var rep Report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Runs) != 1 || rep.Runs[0].Complete || !strings.Contains(rep.Runs[0].Error, "drop clone") || !strings.Contains(rep.Runs[0].Error, "55006") {
		t.Fatalf("run result %+v: want incomplete with the drop failure (55006 object_in_use) as run error", rep.Runs)
	}
}

// Review round 3, finding 2: on an early return (here: the observer fails),
// convoy must stop the DDL goroutine and wait for it before closing the
// migration session, so the session is never used concurrently (run with -race)
// and no DDL is left running.
func TestConvoyEarlyReturnWaitsForDDL(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	name := clone.Prefix + "it_spike_convoy_early"
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := clone.Drop(ctx, a, name); err != nil {
			t.Errorf("drop: %v", err)
		}
	})
	cfg := a.Config().Copy()
	cfg.Database = name
	broken, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	_ = broken.Close(ctx) // every observer query fails at once

	start := time.Now()
	_, _, err = convoy(ctx, env{cfg: cfg, observer: broken, hold: 3 * time.Second}, "")
	if err == nil || !strings.Contains(err.Error(), "observe") {
		t.Fatalf("err = %v, want the observer error", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("early return took %v: it waited for the hold instead of cancelling the DDL", took)
	}
	var running int
	if err := a.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = $1 AND state <> 'idle'`, name).Scan(&running); err != nil {
		t.Fatal(err)
	}
	if running != 0 {
		t.Fatalf("%d backends still active on the clone after convoy returned", running)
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
