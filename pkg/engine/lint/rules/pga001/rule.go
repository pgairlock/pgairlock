// Package pga001 is lint rule PGA001: Index created without CONCURRENTLY.
package pga001

import (
	"embed"
	"slices"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA001"

// Fix is the safe alternative reported with each finding.
const Fix = "use CREATE INDEX CONCURRENTLY in a file whose first line is -- pgairlock:no-transaction"

// FixUnique is the safe alternative for ADD CONSTRAINT … UNIQUE / PRIMARY KEY.
const FixUnique = "build the index first with CREATE UNIQUE INDEX CONCURRENTLY in a file whose first line is -- pgairlock:no-transaction; for a primary key with nullable columns, first backfill nulls and for each column ADD CONSTRAINT CHECK (col IS NOT NULL) NOT VALID, VALIDATE CONSTRAINT, then SET NOT NULL using the validated check (PG 12+); then ADD CONSTRAINT … UNIQUE USING INDEX (PRIMARY KEY USING INDEX for a key); use a short lock_timeout for ACCESS EXCLUSIVE steps"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "2" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"require-concurrent-index-creation"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	for _, s := range p.Statements {
		if s.OnlyNewTables() {
			continue
		}
		if s.Operation == plan.CreateIndex {
			out = append(out, lint.At(ID, lint.Error, s, "CREATE INDEX on "+s.Subjects[0]+" without CONCURRENTLY blocks writes for the whole build").WithFix(lint.ToolIndexFix(p.Script.Tool, Fix)))
		} else if slices.Contains(s.Operations, plan.AddUniqueOp) {
			out = append(out, lint.At(ID, lint.Error, s, "ADD CONSTRAINT … UNIQUE / PRIMARY KEY on "+s.Subjects[0]+" builds its index under ACCESS EXCLUSIVE: reads and writes wait for the whole build").WithFix(lint.ToolFix(p.Script.Tool, FixUnique)))
		}
	}
	return out
}
