// Package pga011 is lint rule PGA011: unsafe NOT NULL changes.
package pga011

import (
	"embed"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA011"

// Fix is the safe alternative reported with each finding.
const Fix = "add the column nullable (or with a non-null constant default), backfill in batches, ADD CONSTRAINT CHECK (col IS NOT NULL) NOT VALID, VALIDATE CONSTRAINT, then SET NOT NULL (PG 12+ skips the scan using the validated check), then DROP CONSTRAINT; use a short lock_timeout for ACCESS EXCLUSIVE steps"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"avoid-unsafe-not-null"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	for _, s := range p.Statements {
		if s.NewTable {
			continue
		}
		for _, c := range s.Alter {
			var message string
			switch {
			case c.Op == parse.AddColumn && c.NotNull && !c.HasDefault:
				message = "ADD COLUMN " + c.Name + " NOT NULL without DEFAULT on " + s.Table + " fails on a non-empty table: column contains null values"
			case c.Op == parse.SetNotNull:
				message = "SET NOT NULL on " + s.Table + "." + c.Name + " takes ACCESS EXCLUSIVE and scans the whole table unless a validated CHECK proves non-nullness (PG 12+)"
			}
			if message != "" {
				out = append(out, lint.At(ID, lint.Error, s, message).WithFix(Fix))
			}
		}
	}
	return out
}
