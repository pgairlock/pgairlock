// Package pga009 is lint rule PGA009: RENAME of a table or column.
package pga009

import (
	"embed"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA009"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"renaming-column", "renaming-table"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	for _, s := range p.Statements {
		if s.Operation == plan.RenameOp && !s.NewTable {
			out = append(out, lint.At(ID, lint.Error, s, "RENAME "+s.Rename.Object+" on "+s.Subjects[0]+" breaks old application queries that use the old name"))
		}
	}
	return out
}
