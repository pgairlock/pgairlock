// Package atk005b is ATK-005b: blocked writes during an index build.
package atk005b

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
const ID = "ATK-005b"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type atk struct{}

func init() { attack.Register(atk{}) }

func (atk) ID() string { return ID }

func (atk) Fixtures() attack.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return attack.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

// Subjects: tables of index statements that require ATK-005b.
func (atk) Subjects(p plan.Plan) []string {
	var out []string
	for _, s := range p.Statements {
		for _, r := range s.Requires {
			if r == ID && len(s.Subjects) > 0 && !contains(out, s.Subjects[0]) {
				out = append(out, s.Subjects[0])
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

// Run: write probes on the table while the migration runs; the build window is
// observed in pg_stat_progress_create_index. Broke: any write stall over
// budget. Held: the window overlapped write slots with complete coverage and
// the stall stayed within budget. Otherwise inconclusive.
func (atk) Params(_ attack.Env, table string) proof.AttackParams {
	return proof.AttackParams{"table": table}
}

func (a atk) Run(ctx context.Context, env attack.Env, table string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Status: proof.AttackInconclusive,
		Params: a.Params(env, table), Invariant: "write_stall_budget." + table}
	fail := func(why string) proof.Attack {
		res.Report = fmt.Sprintf("Tried to write to %s during the index build, expected to observe the build, got: %s", table, why)
		return res
	}
	cfg, drop, err := env.NewClone(ctx, "atk005b")
	if err != nil {
		return fail("no clone: " + err.Error())
	}
	defer func() { _ = drop() }()
	mig, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fail(err.Error())
	}
	defer mig.Close(ctx)
	r, err := probe.StartWith(ctx, env.ProbeConfig(cfg), attack.Targets([]string{table}, probe.Write), env.Probe)
	if err != nil {
		return fail("probes: " + err.Error())
	}
	pid := mig.PgConn().PID()
	done := make(chan attack.Migration, 1)
	go func() { done <- env.Migrate(ctx, mig) }()

	var first, last time.Time
	var m *attack.Migration
	for m == nil {
		var phase string
		err := env.Observer.QueryRow(ctx, `SELECT phase FROM pg_stat_progress_create_index WHERE pid = $1`, pid).Scan(&phase)
		if err == nil && phase != "initializing" {
			now := time.Now()
			if first.IsZero() {
				first = now
			}
			last = now
		}
		select {
		case got := <-done:
			m = &got
		default:
			time.Sleep(2 * time.Millisecond)
		}
	}
	series := r.Stop()
	var ids attack.ProbeIDs
	overlap := 0
	for _, s := range series {
		ids = attack.RecordProbe(env.Add, s, env.Probe.Interval)
		for _, smp := range s.Samples {
			if !first.IsZero() && !smp.ScheduledAt.Before(first) && !smp.ScheduledAt.After(last) {
				overlap++
			}
		}
	}
	window := 0.0
	if !first.IsZero() {
		window = float64(last.Sub(first).Microseconds()) / 1000
	}
	start := first
	if start.IsZero() {
		start = time.Now()
	}
	w := env.Add(proof.Observation{Type: "index_build_window_ms", Subject: table, Value: attack.Num(window),
		ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA([]any{first, last, overlap})})
	res.Evidence = append(ids.Evidence(), w)

	budgetMS := env.Budget(res.Invariant)
	budget := float64(budgetMS)
	switch {
	case ids.Max > budget:
		res.Status = proof.AttackBroke
		res.Report = fmt.Sprintf("Tried writes on %s during a %.0f ms index build, expected write stalls at most %d ms, got %.0f ms.", table, window, budgetMS, ids.Max)
	case !m.Completed:
		res.Report = fmt.Sprintf("Tried writes on %s during the index build, got a failed migration (%s).", table, m.SQLState)
	case first.IsZero() || overlap == 0:
		res.Report = fmt.Sprintf("Tried writes on %s during the index build, expected the build window to overlap write slots, got window %.0f ms with %d overlapping slots (table too small?).", table, window, overlap)
	case ids.Errors > 0 || ids.Gaps > 0:
		res.Report = fmt.Sprintf("Tried writes on %s during the index build, got incomplete_probe_coverage (%d errors, %d gaps).", table, ids.Errors, ids.Gaps)
	default:
		res.Status = proof.AttackHeld
		res.Report = fmt.Sprintf("Tried writes on %s during a %.0f ms index build (%d overlapping slots), expected write stalls at most %d ms, got %.0f ms.", table, window, overlap, budgetMS, ids.Max)
	}
	return res
}
