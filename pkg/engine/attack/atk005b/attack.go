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
// observed in pg_stat_progress_create_index. Decide judges the in-window
// samples on their heavyweight-lock wait bounds (lock_wait/v1).
func (atk) Params(_ attack.Env, table string) proof.AttackParams {
	return proof.AttackParams{"table": table}
}

func (atk) Invariant(table string) string { return "write_stall_budget." + table }

func (a atk) Run(ctx context.Context, env attack.Env, table string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Params: a.Params(env, table), Invariant: a.Invariant(table)}
	fail := func(why string) proof.Attack {
		res.Status, why = decideRun(runFacts{stopped: why}, Result{}, "")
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
	// The lock sampler covers every sample: stopped after r.Stop.
	var obsCfg *pgx.ConnConfig
	if env.Observer != nil {
		obsCfg = env.Observer.Config()
	}
	ls := attack.StartLockSampler(ctx, obsCfg, r)
	pid := mig.PgConn().PID()
	done := make(chan attack.Migration, 1)
	go func() { done <- env.Migrate(ctx, mig) }()

	// Sampler: w_start = first row in a build phase (after initializing);
	// w_end = first row after the last such row, or the migration's end.
	var wStart, wEnd time.Time
	inBuild := false
	var m *attack.Migration
	for m == nil {
		var phase string
		err := env.Observer.QueryRow(ctx, `SELECT phase FROM pg_stat_progress_create_index WHERE pid = $1`, pid).Scan(&phase)
		now := time.Now()
		building := err == nil && phase != "initializing"
		switch {
		case building && wStart.IsZero():
			wStart, inBuild = now, true
		case building:
			inBuild, wEnd = true, time.Time{}
		case inBuild:
			inBuild, wEnd = false, now
		}
		select {
		case got := <-done:
			m = &got
		default:
			time.Sleep(2 * time.Millisecond)
		}
	}
	migEnd := time.Now()
	if !wStart.IsZero() && wEnd.IsZero() {
		wEnd = migEnd
	}
	series := r.Stop()
	lp := ls.Stop()
	win := Window{Start: wStart, End: wEnd, Observed: !wStart.IsZero()}
	budgetMS := env.Budget(res.Invariant)
	var samples []probe.Sample
	var target probe.Target
	for _, sr := range series {
		samples, target = append(samples, sr.Samples...), sr.Target
	}
	samples = probe.WithLockWaits(samples, lp.Polls, lp.Interval, lp.Err)
	dec, why := Decide(samples, win, budgetMS, env.Probe.Interval)
	// In-window samples are the attack's evidence, with their lock waits;
	// out-of-window ones are reported only. The status stays Decide's.
	ids := attack.RecordProbeAndLocks(env.Add, probe.Series{Target: target, Samples: dec.InWindow}, env.Probe.Interval,
		time.Duration(budgetMS)*time.Millisecond, lp)
	windowMS := 0.0
	start := migEnd
	if win.Observed {
		windowMS, start = float64(wEnd.Sub(wStart).Microseconds())/1000, wStart
	}
	w := env.Add(proof.Observation{Type: "index_build_window_ms", Subject: table, Value: attack.Num(windowMS),
		ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA([]any{wStart, wEnd, dec.SlotsInWindow})})
	out := env.Add(proof.Observation{Type: "out_of_window_write_stall_ms", Subject: table, Value: attack.Num(dec.OutOfWindowMaxMS),
		ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA(dec.OutOfWindow)})
	res.Evidence = append(ids.Evidence(), w, out)
	res.Status, why = decideRun(runFacts{migrationCompleted: m.Completed, sqlState: m.SQLState}, dec, why)
	res.Report = fmt.Sprintf("Tried writes on %s during a %.0f ms index build (%d slots inside), expected in-window writes to wait on locks at most %d ms, got %s; out-of-window max latency %.0f ms (reported only).",
		table, windowMS, dec.SlotsInWindow, budgetMS, why, dec.OutOfWindowMaxMS)
	return res
}
