// Package atk006 is ATK-006, the autovacuum-style blocker: a session holds
// SHARE UPDATE EXCLUSIVE on the table (the lock an autovacuum holds), the
// migration queues for a conflicting lock, and every later write queues
// behind the migration.
package atk006

import (
	"context"
	"embed"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ID is the attack id.
const ID = "ATK-006"

// DefaultHoldMS is the catalog default hold of the blocker (the ATK-005a placeholder).
const DefaultHoldMS = 5000

//go:embed doc.md bad.sql good.sql
var files embed.FS

type atk struct{}

func init() { attack.Register(atk{}) }

func (atk) ID() string { return ID }

func (atk) Fixtures() attack.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return attack.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

// Subjects: every table of a statement that requires ATK-006.
func (atk) Subjects(p plan.Plan) []string {
	var out []string
	for _, s := range p.Statements {
		if !slices.Contains(s.Requires, ID) {
			continue
		}
		for _, t := range s.Subjects {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out
}

func holdMS(p proof.AttackParams) int {
	if v, ok := p["hold_ms"].(float64); ok && v >= 1000 && v <= 30000 {
		return int(v)
	}
	return DefaultHoldMS
}

func (atk) Params(env attack.Env, table string) proof.AttackParams {
	return proof.AttackParams{"table": table, "hold_ms": float64(holdMS(env.Params))}
}

func (atk) Invariant(table string) string { return "write_stall_budget." + table }

// Run: session B holds SHARE UPDATE EXCLUSIVE for hold_ms; write probes run
// on the table; the migration starts. Materialized when the migration is seen
// waiting with B among its blockers and a write probe is seen waiting with the
// migration among its blockers. The status is Decide's.
func (a atk) Run(ctx context.Context, env attack.Env, table string) proof.Attack {
	hold := holdMS(env.Params)
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Params: a.Params(env, table), Invariant: a.Invariant(table)}
	fail := func(why string) proof.Attack {
		res.Status, why = Decide(Outcome{Stopped: why})
		res.Report = fmt.Sprintf("Tried a %d ms SHARE UPDATE EXCLUSIVE blocker on %s, expected the conflict to materialize, got: %s", hold, table, why)
		return res
	}
	cfg, drop, err := env.NewClone(ctx, "atk006")
	if err != nil {
		return fail("no clone: " + err.Error())
	}
	defer func() { _ = drop() }()

	blocker, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fail(err.Error())
	}
	defer blocker.Close(ctx)
	mig, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fail(err.Error())
	}
	defer mig.Close(ctx)

	r, err := probe.StartWith(ctx, env.ProbeConfig(cfg), attack.Targets([]string{table}, probe.Write), env.Probe)
	if err != nil {
		return fail("probes: " + err.Error())
	}
	var obsCfg *pgx.ConnConfig
	if env.Observer != nil {
		obsCfg = env.Observer.Config()
	}
	// The lock sampler covers every sample of the window: started before the
	// blocker takes its lock, stopped after r.Stop (all samples finished).
	ls := attack.StartLockSampler(ctx, obsCfg, r)
	stopped := false
	defer func() {
		if !stopped {
			r.Stop()
			ls.Stop()
		}
	}()

	if _, err := blocker.PgConn().Exec(ctx, "BEGIN; LOCK TABLE "+attack.QuoteTable(table)+" IN SHARE UPDATE EXCLUSIVE MODE").ReadAll(); err != nil {
		return fail("blocker: " + err.Error())
	}
	holdStart := time.Now()
	blockerPID, migPID := blocker.PgConn().PID(), mig.PgConn().PID()

	done := make(chan attack.Migration, 1)
	go func() { done <- env.Migrate(ctx, mig) }()

	var migWaited, probeQueued bool
	var m *attack.Migration
	deadline := holdStart.Add(time.Duration(hold) * time.Millisecond)
	for time.Now().Before(deadline) && m == nil {
		if !migWaited {
			_ = env.Observer.QueryRow(ctx, `SELECT coalesce(wait_event_type = 'Lock' AND $2 = ANY(pg_blocking_pids(pid)), false)
				FROM pg_stat_activity WHERE pid = $1`, migPID, blockerPID).Scan(&migWaited)
		}
		if migWaited && !probeQueued {
			_ = env.Observer.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE application_name = 'pgairlock_probe_write'
				AND wait_event_type = 'Lock' AND $1 = ANY(pg_blocking_pids(pid)))`, migPID).Scan(&probeQueued)
		}
		select {
		case got := <-done:
			m = &got
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if d := time.Until(deadline); d > 0 && m != nil {
		time.Sleep(d) // keep the blocker for its full hold even after the DDL gave up
	}
	_, _ = blocker.PgConn().Exec(ctx, "COMMIT").ReadAll()
	if m == nil {
		got := <-done
		m = &got
	}
	windowEnd := time.Now() // the blocker released and the DDL returned
	series := r.Stop()
	lp := ls.Stop()
	stopped = true

	budgetMS := env.Budget(res.Invariant)
	budget := time.Duration(budgetMS) * time.Millisecond
	tol := probe.CoverageTolerance(env.Probe.Interval, budget)
	var ids attack.ProbeIDs
	if len(series) == 0 {
		ids.Gaps, ids.Lock = 1, probe.LockUnobserved
	}
	for _, s := range series {
		ids = attack.RecordProbeLocks(env.Add, s, env.Probe.Interval, tol, budget, holdStart, windowEnd, lp)
	}
	mat := env.Add(proof.Observation{Type: "convoy_materialized", Subject: table, Value: attack.Num(b2f(migWaited && probeQueued)),
		ScheduledAt: attack.Ts(holdStart), StartedAt: attack.Ts(holdStart), SHA: attack.SHA([]any{"share_update_exclusive", migWaited, probeQueued, hold})})
	res.Evidence = append(ids.Evidence(), mat)

	outcome := "committed"
	if !m.Completed {
		outcome = "failed with " + m.SQLState
	}
	status, why := Decide(outcomeOf(ids, budgetMS, migWaited, probeQueued, *m))
	res.Status = status
	res.Report = fmt.Sprintf("Tried a %d ms SHARE UPDATE EXCLUSIVE blocker (autovacuum-style) on %s, expected writes to wait on locks at most %d ms and the DDL to commit or give up with 55P03, got %s (write lock wait ≥ %.0f ms, judged %s; total write latency %.0f ms; DDL %s).",
		hold, table, budgetMS, why, ids.LockLowerMS, ids.Lock, ids.Max, outcome)
	return res
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// outcomeOf is what Decide judges: under lock_wait/v1 the write stall is the
// proven lock wait of the write series; a lock wait the sampler could not
// bound within the budget counts as incomplete coverage, like a gap (as ATK-005a).
func outcomeOf(ids attack.ProbeIDs, budgetMS int64, migWaited, probeQueued bool, m attack.Migration) Outcome {
	gaps := ids.Gaps
	if ids.Lock != probe.LockBroken && ids.Lock != probe.LockHeld {
		gaps++
	}
	return Outcome{MigrationWaited: migWaited, ProbeQueued: probeQueued, MaxWriteStallMS: ids.LockLowerMS,
		ProbeLowerBound: ids.Lower, ProbeErrors: ids.Errors, ProbeGaps: gaps, BudgetMS: budgetMS,
		DDLCompleted: m.Completed, SQLState: m.SQLState}
}
