// Package pga001 is lint rule PGA001: Index created without CONCURRENTLY.
package pga001

import (
	"embed"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA001"

// Fix is the safe alternative reported with each finding.
const Fix = "use CREATE INDEX CONCURRENTLY in a file whose first line is -- pgairlock:no-transaction"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"require-concurrent-index-creation"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	for _, s := range p.Statements {
		if s.Operation == plan.CreateIndex && !s.NewTable {
			out = append(out, lint.At(ID, lint.Error, s, "CREATE INDEX on "+s.Subjects[0]+" without CONCURRENTLY blocks writes for the whole build").WithFix(Fix))
		}
	}
	return out
}
