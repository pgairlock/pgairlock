// Package atk005a is ATK-005a, the lock convoy: a long reader holds ACCESS
// SHARE, the migration queues for its lock, and every later reader queues
// behind the migration.
package atk005a

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ID is the attack id.
const ID = "ATK-005a"

// DefaultHoldMS is the catalog default hold of the long reader (spec placeholder).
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

// Subjects: every table of a statement that requires ATK-005a.
func (atk) Subjects(p plan.Plan) []string {
	var out []string
	for _, s := range p.Statements {
		for _, r := range s.Requires {
			if r == ID {
				for _, t := range s.Subjects {
					if !contains(out, t) {
						out = append(out, t)
					}
				}
			}
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func holdMS(p proof.AttackParams) int {
	if v, ok := p["hold_ms"].(float64); ok && v >= 1000 && v <= 30000 {
		return int(v)
	}
	return DefaultHoldMS
}

// Run: session A holds ACCESS SHARE for hold_ms; read probes run on the table;
// the migration starts. Materialized when the migration is seen waiting with A
// among its blockers and a read probe is seen waiting with the migration among
// its blockers. Held: read stall within budget and the DDL committed or failed
// with 55P03. Broke: read stall over budget. Otherwise inconclusive.
func (atk) Params(env attack.Env, table string) proof.AttackParams {
	return proof.AttackParams{"table": table, "hold_ms": float64(holdMS(env.Params))}
}

func (a atk) Run(ctx context.Context, env attack.Env, table string) proof.Attack {
	hold := holdMS(env.Params)
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Status: proof.AttackInconclusive,
		Params: a.Params(env, table), Invariant: "read_stall_budget." + table}
	fail := func(why string) proof.Attack {
		res.Report = fmt.Sprintf("Tried a %d ms lock convoy on %s, expected the conflict to materialize, got: %s", hold, table, why)
		return res
	}
	cfg, drop, err := env.NewClone(ctx, "atk005a")
	if err != nil {
		return fail("no clone: " + err.Error())
	}
	defer func() { _ = drop() }()

	reader, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fail(err.Error())
	}
	defer reader.Close(ctx)
	mig, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fail(err.Error())
	}
	defer mig.Close(ctx)

	r, err := probe.StartWith(ctx, env.ProbeConfig(cfg), attack.Targets([]string{table}, probe.Read), env.Probe)
	if err != nil {
		return fail("probes: " + err.Error())
	}
	stopped := false
	defer func() {
		if !stopped {
			r.Stop()
		}
	}()

	if _, err := reader.PgConn().Exec(ctx, "BEGIN; SELECT 1 FROM "+pgx.Identifier(split(table)).Sanitize()+" LIMIT 1").ReadAll(); err != nil {
		return fail("reader: " + err.Error())
	}
	holdStart := time.Now()
	readerPID, migPID := reader.PgConn().PID(), mig.PgConn().PID()

	done := make(chan attack.Migration, 1)
	go func() { done <- env.Migrate(ctx, mig) }()

	var migWaited, probeQueued bool
	var m *attack.Migration
	deadline := holdStart.Add(time.Duration(hold) * time.Millisecond)
	for time.Now().Before(deadline) && m == nil {
		if !migWaited {
			_ = env.Observer.QueryRow(ctx, `SELECT coalesce(wait_event_type = 'Lock' AND $2 = ANY(pg_blocking_pids(pid)), false)
				FROM pg_stat_activity WHERE pid = $1`, migPID, readerPID).Scan(&migWaited)
		}
		if migWaited && !probeQueued {
			_ = env.Observer.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE application_name = 'pgairlock_probe_read'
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
		time.Sleep(d) // keep the long reader for its full hold even after the DDL gave up
	}
	_, _ = reader.PgConn().Exec(ctx, "COMMIT").ReadAll()
	if m == nil {
		got := <-done
		m = &got
	}
	series := r.Stop()
	stopped = true

	var ids attack.ProbeIDs
	for _, s := range series {
		ids = attack.RecordProbe(env.Add, s, env.Probe.Interval)
	}
	mat := env.Add(proof.Observation{Type: "convoy_materialized", Subject: table, Value: attack.Num(b2f(migWaited && probeQueued)),
		ScheduledAt: attack.Ts(holdStart), StartedAt: attack.Ts(holdStart), SHA: attack.SHA([]any{migWaited, probeQueued, hold})})
	res.Evidence = append(ids.Evidence(), mat)

	outcome := "committed"
	if !m.Completed {
		outcome = "failed with " + m.SQLState
	}
	budgetMS := env.Budget(res.Invariant)
	budget := float64(budgetMS)
	switch {
	case ids.Max > budget:
		res.Status = proof.AttackBroke
		res.Report = fmt.Sprintf("Tried a %d ms reader on %s, expected reads to stall at most %d ms, got a %.0f ms read stall (DDL %s).", hold, table, budgetMS, ids.Max, outcome)
	case !migWaited || !probeQueued:
		res.Report = fmt.Sprintf("Tried a %d ms reader on %s, expected the migration to queue behind it and reads behind the migration, got migration waiting=%v, read queued=%v (DDL %s).", hold, table, migWaited, probeQueued, outcome)
	case ids.Errors > 0 || ids.Gaps > 0:
		res.Report = fmt.Sprintf("Tried a %d ms reader on %s, got incomplete read probes (%d errors, %d gaps).", hold, table, ids.Errors, ids.Gaps)
	case m.Completed || m.SQLState == "55P03":
		res.Status = proof.AttackHeld
		res.Report = fmt.Sprintf("Tried a %d ms reader on %s, expected reads to stall at most %d ms, got %.0f ms (DDL %s).", hold, table, budgetMS, ids.Max, outcome)
	default:
		res.Report = fmt.Sprintf("Tried a %d ms reader on %s, got DDL %s: %s.", hold, table, outcome, m.Error)
	}
	return res
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func split(t string) []string {
	for i := 0; i < len(t); i++ {
		if t[i] == '.' {
			return []string{t[:i], t[i+1:]}
		}
	}
	return []string{t}
}
