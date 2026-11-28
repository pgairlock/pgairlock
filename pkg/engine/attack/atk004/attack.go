// Package atk004 is ATK-004, rollback: on twin clones, apply V then U to the
// work copy and compare it with the pristine reference, schema with
// pg-schema-diff (supported object model only) and data with the rehearsal
// checksum definition.
package atk004

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/stripe/pg-schema-diff/pkg/diff"
)

// ID is the attack id.
const ID = "ATK-004"

// Invariants checked by this attack.
const (
	Invariant     = "rollback_restores_schema"
	DataInvariant = "rollback_restores_data"
)

//go:embed doc.md bad.sql good.sql
var files embed.FS

type atk struct{}

func init() { attack.Register(atk{}) }

func (atk) ID() string { return ID }

func (atk) Fixtures() attack.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return attack.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

// Subjects: runs once when any statement requires ATK-004.
func (atk) Subjects(p plan.Plan) []string {
	if p.Requires(ID) {
		return []string{""}
	}
	return nil
}

func (atk) Params(attack.Env, string) proof.AttackParams { return proof.AttackParams{} }

// outsideModel matches statements on objects the comparison model does not cover.
var outsideModel = regexp.MustCompile(`(?is)^\s*(COMMENT\s+ON|CREATE\s+DOMAIN|ALTER\s+DOMAIN|DROP\s+DOMAIN|CREATE\s+TYPE|ALTER\s+TYPE|DROP\s+TYPE|GRANT|REVOKE|SECURITY\s+LABEL)\b`)

func unsupported(plans ...*plan.Plan) []string {
	var out []string
	for _, p := range plans {
		if p == nil {
			continue
		}
		for _, s := range p.Statements {
			if m := outsideModel.FindStringSubmatch(s.SQL); m != nil {
				out = append(out, fmt.Sprintf("%s statement %d (%s)", p.File.Name, s.N, strings.ToUpper(strings.Join(strings.Fields(m[1]), " "))))
			}
		}
	}
	return out
}

func openDB(cfg *pgx.ConnConfig) *sql.DB { return stdlib.OpenDB(*cfg) }

// Run: twin clones R (reference) and W (work); apply V then U to W; compare.
// Held: empty schema plan within the model and equal data (a column order
// difference only is a warning). Broke: U failed, the plan is not empty, or
// data differs. Inconclusive: no U, a touched object outside the model, or the
// comparison failed.
func (a atk) Run(ctx context.Context, env attack.Env, _ string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Status: proof.AttackInconclusive, Params: a.Params(env, ""), Invariant: Invariant}
	report := func(format string, args ...any) proof.Attack {
		res.Report = "Tried V then U on a fresh clone, " + fmt.Sprintf(format, args...)
		return res
	}
	if env.Undo == nil {
		return report("expected a down migration, got none (no_down_migration).")
	}
	if out := unsupported(&env.Plan, env.Undo); len(out) > 0 {
		for _, o := range out {
			env.NotChecked(o, "touches an object outside the schema comparison model (pg-schema-diff); rollback not verified")
		}
		return report("expected only objects inside the comparison model, got %s.", strings.Join(out, ", "))
	}
	ref, work, drop, err := env.Twin(ctx, "atk004")
	if err != nil {
		return report("got no clones: %v.", err)
	}
	defer func() { _ = drop() }()
	w, err := pgx.ConnectConfig(ctx, work)
	if err != nil {
		return report("got %v.", err)
	}
	if m := env.Migrate(ctx, w); !m.Completed {
		_ = w.Close(ctx)
		return report("got V failing on the attack clone (%s).", m.SQLState)
	}
	u := env.MigrateUndo(ctx, w)
	_ = w.Close(ctx)
	start := time.Now()
	if !u.Completed {
		o := env.Add(proof.Observation{Type: "rollback_failed", Subject: env.Undo.File.Name, Value: attack.Num(float64(u.Statement)),
			ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: env.Undo.File.SHA, Error: "SQLSTATE " + u.SQLState + ": " + u.Error})
		res.Evidence = []string{o}
		res.Status = proof.AttackBroke
		return report("expected U to succeed, got statement %d failing with %s: %s.", u.Statement, u.SQLState, u.Error)
	}

	refDB, workDB := openDB(ref), openDB(work)
	defer refDB.Close()
	defer workDB.Close()
	pl, err := diff.Generate(ctx, diff.DBSchemaSource(workDB), diff.DBSchemaSource(refDB), diff.WithDoNotValidatePlan(),
		diff.WithIncludeSchemas("public"))
	if err != nil {
		return report("got the schema comparison failing (%v); rollback not verified.", err)
	}
	var stmts []string
	for _, s := range pl.Statements {
		stmts = append(stmts, strings.TrimSuffix(strings.TrimSpace(s.ToSQL()), ";"))
	}
	schemaObs := env.Add(proof.Observation{Type: "schema_diff_statements", Subject: "public", Value: attack.Num(float64(len(stmts))),
		ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA(stmts)})
	res.Evidence = []string{schemaObs}

	var dataBad []string
	for _, d := range env.CompareData(ctx, ref, work, env.Plan.Subjects()) {
		now := attack.Ts(time.Now())
		b := proof.Observation{Type: "table_checksum_before", Subject: d.Table, ScheduledAt: now, StartedAt: now, SHA: d.SHARef, Value: attack.Num(float64(d.RowsRef))}
		af := proof.Observation{Type: "table_checksum_after", Subject: d.Table, ScheduledAt: now, StartedAt: now, SHA: d.SHAWork, Value: attack.Num(float64(d.RowsWork))}
		if d.Err != nil {
			b.Value, b.Error, b.SHA = nil, d.Err.Error(), attack.SHA(d.Err.Error())
			af.Value, af.Error, af.SHA = nil, d.Err.Error(), attack.SHA(d.Err.Error())
		}
		bid, aid := env.Add(b), env.Add(af)
		res.Evidence = append(res.Evidence, bid, aid)
		switch {
		case d.Err != nil:
			dataBad = append(dataBad, d.Table+": "+d.Err.Error())
		case d.SHARef != d.SHAWork:
			dataBad = append(dataBad, fmt.Sprintf("%s: data differs (%d rows before, %d after)", d.Table, d.RowsRef, d.RowsWork))
		}
		if d.ColumnOrderDiffers && d.Err == nil {
			env.Warn(fmt.Sprintf("column order of %s differs after rollback", d.Table), []string{schemaObs})
		}
	}
	switch {
	case len(stmts) > 0:
		res.Status = proof.AttackBroke
		return report("expected an empty schema plan, got %d statement(s): %s.", len(stmts), strings.Join(stmts, "; "))
	case len(dataBad) > 0:
		res.Status = proof.AttackBroke
		return report("expected the data restored, got %s.", strings.Join(dataBad, "; "))
	}
	res.Status = proof.AttackHeld
	return report("expected an empty schema plan and equal data, got an empty plan and equal checksums on %s.", strings.Join(env.Plan.Subjects(), ", "))
}
