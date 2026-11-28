// Package atk004 is ATK-004, rollback (V then U on a fresh clone, compared
// with pg-schema-diff). In this version it is a stub: it always reports
// inconclusive, which makes the required invariant amber, never held.
package atk004

import (
	"context"
	"embed"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ID is the attack id.
const ID = "ATK-004"

// Invariant is the schema invariant this attack checks.
const Invariant = "rollback_restores_schema"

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

// Run is a stub until the pg-schema-diff comparison lands.
func (atk) Run(_ context.Context, env attack.Env, _ string) proof.Attack {
	res := proof.Attack{ID: ID, Origin: proof.OriginCatalog, Status: proof.AttackInconclusive, Params: proof.AttackParams{}, Invariant: Invariant}
	if env.Undo == nil {
		res.Report = "Tried to roll back, expected a down migration, got none (no_down_migration)."
		return res
	}
	res.Report = "Tried to roll back, expected an empty schema diff and equal data, got no result: the schema comparison is not implemented yet (stub)."
	return res
}
