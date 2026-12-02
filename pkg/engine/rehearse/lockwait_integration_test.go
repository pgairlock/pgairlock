//go:build integration

package rehearse_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func obsIndex(p proof.Proof) map[string]proof.Observation {
	m := map[string]proof.Observation{}
	for _, o := range p.Observations {
		m[o.ID] = o
	}
	return m
}

func ms(t *testing.T, n *proof.Number) float64 {
	t.Helper()
	if n == nil {
		t.Fatal("missing number")
	}
	v, err := strconv.ParseFloat(n.String(), 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// lockWaitEvidence checks the shape every lock_wait/v1 rehearsal must have:
// the evaluation mode, a probe_lock_wait_ms per probe series of each trial
// that probes, cited next to the probe_stall_ms by every stall invariant, and
// one lab_noise_ms per probed trial.
func lockWaitEvidence(t *testing.T, p proof.Proof) {
	t.Helper()
	if p.Evaluation != proof.EvalLockWaitV1 {
		t.Fatalf("evaluation %q, want %s", p.Evaluation, proof.EvalLockWaitV1)
	}
	obs := obsIndex(p)
	for _, tr := range p.Trials {
		stalls, locks, noise := map[string]bool{}, map[string]bool{}, 0
		for _, id := range tr.ObservationIDs {
			o := obs[id]
			key := string(o.Probe) + "|" + o.Subject
			switch o.Type {
			case "probe_stall_ms":
				stalls[key] = true
			case proof.ObsProbeLockWait:
				locks[key] = true
			case proof.ObsLabNoise:
				noise++
			}
		}
		for k := range stalls {
			if !locks[k] {
				t.Fatalf("trial %s: series %s has no probe_lock_wait_ms", tr.Clone, k)
			}
		}
		if len(stalls) > 0 && noise != 1 {
			t.Fatalf("trial %s: %d lab_noise_ms observations, want 1", tr.Clone, noise)
		}
	}
	for _, inv := range p.Invariants {
		if !strings.HasPrefix(inv.ID, "read_stall_budget.") && !strings.HasPrefix(inv.ID, "write_stall_budget.") {
			continue
		}
		var stall, lock bool
		for _, id := range inv.Evidence {
			stall = stall || obs[id].Type == "probe_stall_ms"
			lock = lock || obs[id].Type == proof.ObsProbeLockWait
		}
		if !stall || !lock {
			t.Fatalf("%s cites %v: want both probe_stall_ms and probe_lock_wait_ms", inv.ID, inv.Evidence)
		}
	}
}

// brokenByLockWait asserts that the cited evidence holds a probe_lock_wait_ms
// whose proven lower bound exceeds the budget, on a relation lock with a blocker.
func brokenByLockWait(t *testing.T, p proof.Proof, what string, evidence []string, budget int64) {
	t.Helper()
	lockWaitEvidence(t, p)
	obs := obsIndex(p)
	for _, id := range evidence {
		o := obs[id]
		if o.Type != proof.ObsProbeLockWait {
			continue
		}
		lower := ms(t, o.LowerBoundMS)
		t.Logf("%s: %s lock wait [%s, %v] ms, coverage %s %s, wait_event %s, blockers %v, poll %+v",
			what, id, o.LowerBoundMS, o.UpperBoundMS, o.Coverage, o.CoverageReason, o.WaitEvent, o.Blockers, o.PollMS)
		if lower > float64(budget) && o.WaitEvent == "relation" && len(o.Blockers) > 0 {
			return
		}
	}
	t.Fatalf("%s: no cited lock wait proves the break (budget %d ms): %v", what, budget, evidence)
}

// onlyLockCoverage reports whether every amber reason is a stall budget left
// unobserved because the lock sampler could not keep coverage or its bounds
// straddle the budget (spec "Verdict", unobserved).
func onlyLockCoverage(reasons []string) bool {
	for _, r := range reasons {
		switch {
		case strings.Contains(r, "lock-sampler coverage is incomplete"),
			strings.Contains(r, "straddles budget"),
			strings.Contains(r, "has an error: lock sampler"),
			strings.Contains(r, "_stall_budget.") && strings.HasSuffix(r, " is unobserved"):
		default:
			return false
		}
	}
	return len(reasons) > 0
}

// loadGen is a bounded CPU and I/O load on the lab server, test only: workers
// on a scratch database run busy loops and write and sort temp data, each
// statement bounded by statement_timeout, until stopped.
type loadGen struct {
	stop    chan struct{}
	wg      sync.WaitGroup
	queries atomic.Int64
	errs    atomic.Int64
}

func startLoad(t *testing.T, cfg *pgx.ConnConfig, workers int) *loadGen {
	t.Helper()
	g := &loadGen{stop: make(chan struct{})}
	stmts := []string{
		"SELECT count(*) FROM generate_series(1, 3000000) g WHERE g % 7 = 3", // CPU
		"CREATE TEMP TABLE IF NOT EXISTS l AS SELECT g, md5(g::text) m FROM generate_series(1, 300000) g; " + // I/O: temp writes
			"SELECT count(DISTINCT m) FROM l; DROP TABLE l",
	}
	for w := range workers {
		c := cfg.Copy()
		c.RuntimeParams["statement_timeout"] = "5000"
		c.RuntimeParams["work_mem"] = "1MB" // spill sorts to disk
		c.RuntimeParams["temp_buffers"] = "800kB"
		conn, err := pgx.ConnectConfig(context.Background(), c)
		if err != nil {
			t.Fatalf("load worker: %v", err)
		}
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			defer conn.Close(context.Background())
			for i := w; ; i++ {
				select {
				case <-g.stop:
					return
				default:
				}
				if _, err := conn.Exec(context.Background(), stmts[i%len(stmts)]); err != nil {
					g.errs.Add(1)
				}
				g.queries.Add(1)
			}
		}()
	}
	return g
}

func (g *loadGen) Stop() { close(g.stop); g.wg.Wait() }

// hostLoad reads the lab server's CPU time counters and load average where the
// server exposes them (Linux /proc through pg_read_file, superuser only).
func hostLoad(a *pgx.Conn) (busy, total int64, loadavg string) {
	ctx := context.Background()
	var stat string
	if err := a.QueryRow(ctx, "SELECT pg_read_file('/proc/stat', 0, 200)").Scan(&stat); err == nil {
		f := strings.Fields(strings.SplitN(stat, "\n", 2)[0])
		for i, v := range f[1:] {
			n, _ := strconv.ParseInt(v, 10, 64)
			total += n
			if i != 3 && i != 4 { // idle, iowait
				busy += n
			}
		}
	}
	_ = a.QueryRow(ctx, "SELECT pg_read_file('/proc/loadavg')").Scan(&loadavg)
	return busy, total, strings.TrimSpace(loadavg)
}

// ioCounters is a load diagnostic only. pg_stat_io exists from PostgreSQL 16;
// on 14 and 15 ok is false and the log says so instead of printing zeros.
func ioCounters(a *pgx.Conn) (reads, writes int64, ok bool) {
	err := a.QueryRow(context.Background(), "SELECT coalesce(sum(reads), 0)::bigint, coalesce(sum(writes), 0)::bigint FROM pg_stat_io").Scan(&reads, &writes)
	return reads, writes, err == nil
}

// L-AC2: CREATE INDEX CONCURRENTLY rehearsed three times on fresh clones while
// a bounded load generator runs on the lab server. No run may be broken; a
// run is held, or unobserved with its lock-coverage reason. At least one run
// must show a probe sample over the budget without a lock wait over it (a
// stall warning), otherwise the test did not exercise its claim: that is
// logged, and fails only with PGAIRLOCK_REQUIRE_LOAD_STALL=1 (CI logs it, as a
// fast runner may not produce such a sample).
func TestRehearse_ConcurrentIndexHoldsUnderLoad(t *testing.T) {
	ctx := context.Background()
	a := admin(t, golden.ScenarioOptions)
	scratch := fmt.Sprintf("pgairlock_it_load_%d", time.Now().UnixNano()%1_000_000)
	if _, err := a.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)") })
	lcfg, err := pgx.ParseConfig(labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	lcfg.Database = scratch
	workers := 8
	if v, err := strconv.Atoi(os.Getenv("PGAIRLOCK_LOAD_WORKERS")); err == nil && v > 0 {
		workers = v
	}
	exercised := false
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run_%d", run), func(t *testing.T) {
			b0, t0, _ := hostLoad(a)
			r0, w0, io0 := ioCounters(a)
			g := startLoad(t, lcfg, workers)
			start := time.Now()
			p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);\n")
			took := time.Since(start)
			g.Stop()
			b1, t1, la := hostLoad(a)
			r1, w1, io1 := ioCounters(a)
			io := "n/a (pg_stat_io needs PostgreSQL 16)"
			if io0 && io1 {
				io = fmt.Sprintf("reads +%d writes +%d", r1-r0, w1-w0)
			}
			cpu := "n/a"
			if t1 > t0 {
				cpu = fmt.Sprintf("%.0f%%", 100*float64(b1-b0)/float64(t1-t0))
			}
			t.Logf("load: %d workers, %d statements (%d errors) in %v; server CPU busy %s, loadavg %q; pg_stat_io %s",
				workers, g.queries.Load(), g.errs.Load(), took.Round(time.Millisecond), cpu, la, io)

			lockWaitEvidence(t, p)
			obs := obsIndex(p)
			for _, o := range p.Observations {
				switch o.Type {
				case proof.ObsLabNoise, "probe_stall_ms":
					t.Logf("  %s %s %s %s: %v", o.ID, o.Type, o.Probe, o.Subject, o.Value)
				case proof.ObsProbeLockWait:
					t.Logf("  %s %s %s %s: [%v, %v] coverage %s %s poll %+v err %q", o.ID, o.Type, o.Probe, o.Subject,
						o.LowerBoundMS, o.UpperBoundMS, o.Coverage, o.CoverageReason, o.PollMS, o.Error)
				}
			}
			inv := invariant(p, "write_stall_budget.public.customer_interactions")
			_, reasons := proof.Evaluate(p)
			switch {
			case p.Verdict == proof.VerdictRed || inv.Status == proof.StatusBroken:
				t.Fatalf("broken under load (verdict %s, write budget %s):\n%s", p.Verdict, inv.Status, reasonsOf(p))
			case inv.Status == proof.StatusUnobserved:
				var why []string
				for _, id := range inv.Evidence {
					if o := obs[id]; o.Type == proof.ObsProbeLockWait {
						why = append(why, o.CoverageReason+o.Error)
					}
				}
				if strings.Join(why, "") == "" && !onlyLockCoverage(reasons) {
					t.Fatalf("write budget unobserved without a lock-coverage reason:\n%s", reasonsOf(p))
				}
				t.Logf("write budget unobserved: %v", why)
			}
			for _, w := range p.Warnings {
				if strings.Contains(w.What, "without a heavyweight-lock wait over it") {
					exercised = true
					t.Logf("exercised: %s %v", w.What, w.Evidence)
				}
			}
		})
	}
	if !exercised {
		msg := "L-AC2 NOT EXERCISED: no probe sample exceeded the budget without a lock wait in 3 runs; raise PGAIRLOCK_LOAD_WORKERS"
		if os.Getenv("PGAIRLOCK_REQUIRE_LOAD_STALL") == "1" {
			t.Fatal(msg)
		}
		t.Log(msg)
	}
}
