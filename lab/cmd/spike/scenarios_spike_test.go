//go:build integration && spike

package main

// Spike measurement tests: they assert timing separations (write stall vs noise
// floor, convoy vs lock_timeout) and depend on runner load, so they are not part
// of the required integration job. Run: go test -tags integration,spike ./lab/cmd/spike

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

func runScenario(t *testing.T, a *pgx.Conn, id string, hold time.Duration) RunResult {
	t.Helper()
	return runScenarioOn(t, a, golden.TestTemplate, id, hold)
}

func runScenarioOn(t *testing.T, a *pgx.Conn, template, id string, hold time.Duration) RunResult {
	t.Helper()
	dropOwn(t, a, clone.Prefix+"it_spike_"+strings.ToLower(id)+"_1")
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
