// Package atk004 is ATK-004, rollback: on twin clones, apply V then U to the
// work copy and compare it with the pristine reference: schema by a catalog
// snapshot of the published supported model (SupportedKinds), data with the
// rehearsal checksum definition.
package atk004

import (
	"context"
	"embed"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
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

// outsideModel matches statements on objects the comparison model does not
// cover: comments, grants, security labels, domains, non-enum types,
// functions, procedures, aggregates, operators, extensions, rules,
// publications and subscriptions.
var outsideModel = regexp.MustCompile(`(?is)^\s*(COMMENT\s+ON|GRANT|REVOKE|SECURITY\s+LABEL|` +
	`(?:CREATE|ALTER|DROP)\s+(?:OR\s+REPLACE\s+)?(?:DOMAIN|TYPE|FUNCTION|PROCEDURE|AGGREGATE|OPERATOR|EXTENSION|RULE|PUBLICATION|SUBSCRIPTION))\b`)

// enumType matches enum type statements, which are inside the model.
var enumType = regexp.MustCompile(`(?is)^\s*(CREATE\s+TYPE\s+\S+\s+AS\s+ENUM|ALTER\s+TYPE\s+\S+\s+(ADD|RENAME)\s+VALUE)\b`)

func unsupported(plans ...*plan.Plan) []string {
	var out []string
	for _, p := range plans {
		if p == nil {
			continue
		}
		for _, s := range p.Statements {
			if m := outsideModel.FindStringSubmatch(s.SQL); m != nil && !enumType.MatchString(s.SQL) {
				out = append(out, fmt.Sprintf("%s statement %d (%s)", p.File.Name, s.N, strings.ToUpper(strings.Join(strings.Fields(m[1]), " "))))
			}
		}
	}
	return out
}

func snapshot(ctx context.Context, cfg *pgx.ConnConfig) (Snapshot, error) {
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer c.Close(ctx)
	return TakeSnapshot(ctx, c)
}

// Run: twin clones R (reference) and W (work); apply V then U to W; compare.
// Held: empty schema diff within the model and equal data (a column order
// difference only is a warning). Broke: U failed, the diff is not empty, or
// data differs. Inconclusive: no U, a touched object outside the model, or the
// comparison failed.
func (atk) Invariant(string) string { return Invariant }

func (a atk) Run(ctx context.Context, env attack.Env, _ string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Params: a.Params(env, ""), Invariant: a.Invariant("")}
	finish := func(f facts) proof.Attack {
		status, why := decide(f)
		res.Status, res.Report = status, "Tried V then U on a fresh clone, "+why
		return res
	}
	report := func(format string, args ...any) proof.Attack { // the run stopped before comparing
		return finish(facts{stopped: fmt.Sprintf(format, args...)})
	}
	if env.Undo == nil {
		return finish(facts{noUndo: true})
	}
	if out := unsupported(&env.Plan, env.Undo); len(out) > 0 {
		for _, o := range out {
			env.NotChecked(o, "touches an object outside the schema comparison model ("+strings.Join(SupportedKinds, ", ")+"); rollback not verified")
		}
		return finish(facts{unsupported: out})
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
		return finish(facts{undoFailed: true, undoStatement: u.Statement, undoSQLState: u.SQLState, undoError: u.Error})
	}

	refSnap, err := snapshot(ctx, ref)
	var workSnap Snapshot
	if err == nil {
		workSnap, err = snapshot(ctx, work)
	}
	if err != nil {
		return report("got the catalog snapshot failing (%v); rollback not verified.", err)
	}
	changes := Diff(workSnap, refSnap)
	schemaObs := env.Add(proof.Observation{Type: "schema_diff_objects", Subject: "catalog", Value: attack.Num(float64(len(changes))),
		ScheduledAt: attack.Ts(start), StartedAt: attack.Ts(start), SHA: attack.SHA(changes)})
	res.Evidence = []string{schemaObs}
	env.NotChecked("comments and grants after rollback", "outside the ATK-004 comparison model ("+strings.Join(SupportedKinds, ", ")+")")

	data := env.CompareData(ctx, ref, work, env.Plan.Subjects())
	for _, d := range data {
		now := attack.Ts(time.Now())
		b := proof.Observation{Type: proof.ObsRollbackChecksumReference, Subject: d.Table, ScheduledAt: now, StartedAt: now, SHA: d.SHARef, Value: attack.Num(float64(d.RowsRef))}
		af := proof.Observation{Type: proof.ObsRollbackChecksumRestored, Subject: d.Table, ScheduledAt: now, StartedAt: now, SHA: d.SHAWork, Value: attack.Num(float64(d.RowsWork))}
		if d.Err != nil {
			b.Value, b.Error, b.SHA = nil, d.Err.Error(), attack.SHA(d.Err.Error())
			af.Value, af.Error, af.SHA = nil, d.Err.Error(), attack.SHA(d.Err.Error())
		}
		bid, aid := env.Add(b), env.Add(af)
		res.Evidence = append(res.Evidence, bid, aid)
		if d.ColumnOrderDiffers && d.Err == nil {
			env.Warn(fmt.Sprintf("column order of %s differs after rollback", d.Table), []string{schemaObs})
		}
	}
	return finish(facts{changes: changes, data: data, compared: len(refSnap), subjects: env.Plan.Subjects()})
}
