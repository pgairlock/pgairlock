// Package pga008 is lint rule PGA008: DROP COLUMN or DROP TABLE (one-way).
package pga008

import (
	"embed"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA008"

// Fix is the safe alternative reported with each finding.
const Fix = "stop reading and writing it in the application, deploy that, then drop it in a later change"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"ban-drop-column", "ban-drop-table"} }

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
		for _, op := range s.Operations {
			if op == plan.DropColumnOp || op == plan.DropTableOp {
				out = append(out, lint.At(ID, lint.Error, s, string(op)+" on "+strings.Join(s.Subjects, ", ")+" is one-way: data and old application queries are lost").WithFix(Fix))
				break
			}
		}
	}
	return out
}
