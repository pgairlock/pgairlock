// Package atk003 is ATK-003: interrupt a CREATE INDEX CONCURRENTLY during its
// build, confirm the cancel, detect the invalid index it leaves, repair it
// (DROP INDEX CONCURRENTLY, then retry the statement) and require every index
// of the table to be valid afterwards.
package atk003

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ID is the attack id.
const ID = "ATK-003"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type atk struct{}

func init() { attack.Register(atk{}) }

func (atk) ID() string { return ID }

func (atk) Fixtures() attack.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return attack.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

// Subjects: tables of CREATE INDEX CONCURRENTLY statements.
func (atk) Subjects(p plan.Plan) []string {
	var out []string
	for _, s := range p.Statements {
		if s.Operation == plan.CreateIndexConcurrently && len(s.Subjects) > 0 && !contains(out, s.Subjects[0]) {
			out = append(out, s.Subjects[0])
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

func (atk) Params(_ attack.Env, table string) proof.AttackParams {
	return proof.AttackParams{"table": table, "cancel_in_phase": "building index"}
}

// invalidIndexes returns the invalid indexes of table.
func invalidIndexes(ctx context.Context, c *pgx.Conn, table string) ([]string, error) {
	rows, err := c.Query(ctx, `SELECT quote_ident(n.nspname) || '.' || quote_ident(ci.relname)
		FROM pg_index i JOIN pg_class ci ON ci.oid = i.indexrelid JOIN pg_namespace n ON n.oid = ci.relnamespace
		WHERE i.indrelid = $1::regclass AND NOT i.indisvalid ORDER BY 1`, attack.QuoteTable(table))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func exec(ctx context.Context, c *pgx.Conn, sql string) error {
	_, err := c.PgConn().Exec(ctx, sql).ReadAll()
	return err
}

func sqlstate(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// Run executes the file's statements up to the CIC on table, starts the CIC,
// cancels it once pg_stat_progress_create_index shows a build phase, and then
// repairs. Held: the cancel was confirmed (57014), an invalid index was
// detected, and after DROP INDEX CONCURRENTLY + retry no invalid index is left.
// Broke: the repair failed, an invalid index remains, or (IF NOT EXISTS) a
// re-run of the file left an invalid index. Otherwise inconclusive.
func (atk) Invariant(table string) string { return "no_invalid_index." + table }

func (a atk) Run(ctx context.Context, env attack.Env, table string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Status: proof.AttackInconclusive,
		Params: a.Params(env, table), Invariant: a.Invariant(table)}
	report := func(format string, args ...any) proof.Attack {
		res.Report = "Tried to interrupt CREATE INDEX CONCURRENTLY on " + table + " during its build, " + fmt.Sprintf(format, args...)
		return res
	}
	var target *plan.Statement
	for i := range env.Plan.Statements {
		s := &env.Plan.Statements[i]
		if s.Operation == plan.CreateIndexConcurrently && len(s.Subjects) > 0 && s.Subjects[0] == table {
			target = s
			break
		}
	}
	if target == nil {
		return report("got no such statement in the plan.")
	}
	if env.Plan.File.Transactional {
		return report("got a transactional file (the statement cannot run; see PGA007).")
	}
	cfg, drop, err := env.NewClone(ctx, "atk003")
	if err != nil {
		return report("got no clone: %v.", err)
	}
	defer func() { _ = drop() }()
	mig, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return report("got %v.", err)
	}
	defer mig.Close(ctx)
	ctl, err := pgx.ConnectConfig(ctx, cfg) // same least-privilege role: may cancel its own backends
	if err != nil {
		return report("got %v.", err)
	}
	defer ctl.Close(ctx)

	for _, s := range env.Plan.Statements {
		if s.N >= target.N {
			break
		}
		if err := exec(ctx, mig, s.SQL); err != nil {
			return report("got a failure in statement %d before it: %v.", s.N, err)
		}
	}

	pid := mig.PgConn().PID()
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- exec(ctx, mig, target.SQL) }()
	var phase string
	var cancelled, finished bool
	var buildErr error
	for !cancelled && !finished {
		var ph string
		if err := env.Observer.QueryRow(ctx, `SELECT phase FROM pg_stat_progress_create_index WHERE pid = $1`, pid).Scan(&ph); err == nil &&
			strings.HasPrefix(ph, "building index") {
			phase = ph
			var ok bool
			if err := ctl.QueryRow(ctx, `SELECT pg_cancel_backend($1)`, pid).Scan(&ok); err == nil && ok {
				cancelled = true
			}
		}
		select {
		case buildErr = <-done:
			finished = true
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if !finished {
		buildErr = <-done
	}
	confirmed := sqlstate(buildErr) == "57014"

	invalid, err := invalidIndexes(ctx, ctl, table)
	if err != nil {
		return report("got %v while looking for invalid indexes.", err)
	}
	cancelObs := env.Add(proof.Observation{Type: "invalid_indexes_after_cancel", Subject: table, Value: attack.Num(float64(len(invalid))),
		ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA([]any{phase, confirmed, invalid})})
	res.Evidence = []string{cancelObs}
	switch {
	case !cancelled:
		return report("expected to observe a build phase and cancel it, got the statement finishing first (%v); table too small?", buildErr)
	case !confirmed:
		return report("expected the cancel to be confirmed with 57014, got %v.", buildErr)
	case len(invalid) == 0:
		return report("expected an invalid index after the cancel in phase %q, got none.", phase)
	}

	// A real re-run of the file, as an interrupted deploy does it: with IF NOT
	// EXISTS the CIC sees the invalid index as existing and skips it, so the
	// index stays invalid unless the file drops it first (DROP INDEX
	// CONCURRENTLY IF EXISTS before the CIC). An invalid index left by a
	// successful re-run breaks the invariant; a re-run that fails is only noted,
	// because the file is then not re-runnable as a whole.
	var rerunWarning string
	var rerunLeft []string
	var rerunObs string
	if target.Index != nil && target.Index.IfNotExists {
		var rerunErr error
		if env.Migrate != nil {
			if m := env.Migrate(ctx, ctl); !m.Completed {
				rerunErr = fmt.Errorf("statement %d: %s", m.Statement, m.Error)
				if m.SQLState != "" {
					rerunErr = &pgconn.PgError{Code: m.SQLState, Message: fmt.Sprintf("statement %d: %s", m.Statement, m.Error)}
				}
			}
		} else {
			rerunErr = exec(ctx, ctl, target.SQL)
		}
		left, err := invalidIndexes(ctx, ctl, table)
		if err != nil {
			return report("got %v while checking a re-run of the file.", err)
		}
		if rerunErr == nil {
			now := time.Now()
			rerunObs = env.Add(proof.Observation{Type: "invalid_indexes_after_rerun", Subject: table, Value: attack.Num(float64(len(left))),
				ScheduledAt: attack.Ts(now), StartedAt: attack.Ts(now), SHA: attack.SHA([]any{left})})
			res.Evidence = append(res.Evidence, rerunObs)
			rerunLeft = left
		} else {
			rerunWarning = fmt.Sprintf(" Warning: a re-run of the file as authored (IF NOT EXISTS) failed: %s %v.", sqlstate(rerunErr), rerunErr)
		}
	}
	cancelInvalid := invalid
	if len(rerunLeft) > 0 {
		invalid = rerunLeft // the re-run applied the rest of the file; repair what it left
	}

	// Repair: drop each invalid index concurrently, then retry the statement as authored.
	var repairErr error
	for _, idx := range invalid {
		if repairErr = exec(ctx, ctl, "DROP INDEX CONCURRENTLY "+idx); repairErr != nil {
			break
		}
	}
	if repairErr == nil {
		repairErr = exec(ctx, ctl, target.SQL)
	}
	after, err := invalidIndexes(ctx, ctl, table)
	if err != nil {
		return report("got %v while checking the repair.", err)
	}
	now := time.Now()
	repairObs := env.Add(proof.Observation{Type: "invalid_indexes_after_repair", Subject: table, Value: attack.Num(float64(len(after))),
		ScheduledAt: attack.Ts(now), StartedAt: attack.Ts(now), SHA: attack.SHA([]any{after, fmt.Sprint(repairErr)})})
	res.Evidence = append(res.Evidence, repairObs)
	switch {
	case len(rerunLeft) > 0:
		res.Status = proof.AttackBroke
		repairNote := "the documented repair (DROP INDEX CONCURRENTLY, then retry) left 0 invalid"
		if repairErr != nil || len(after) > 0 {
			repairNote = fmt.Sprintf("the documented repair also failed (%v, %v invalid)", repairErr, after)
		}
		return report("cancelled in phase %q (57014) leaving %v invalid, expected a re-run of the file to leave every index valid, got %v still invalid (%s) because IF NOT EXISTS skips an invalid index; %s (%s). Drop the index first with DROP INDEX CONCURRENTLY IF EXISTS before the CREATE INDEX CONCURRENTLY.",
			phase, cancelInvalid, rerunLeft, rerunObs, repairNote, repairObs)
	case repairErr != nil:
		res.Status = proof.AttackBroke
		return report("cancelled in phase %q (57014) leaving %d invalid index(es), expected DROP INDEX CONCURRENTLY + retry to succeed, got %s %v.%s", phase, len(invalid), sqlstate(repairErr), repairErr, rerunWarning)
	case len(after) > 0:
		res.Status = proof.AttackBroke
		return report("expected no invalid index after the repair, got %v.%s", after, rerunWarning)
	}
	res.Status = proof.AttackHeld
	return report("cancelled in phase %q (57014) leaving %v invalid, expected DROP INDEX CONCURRENTLY + retry to leave every index valid, got 0 invalid indexes.%s", phase, invalid, rerunWarning)
}
