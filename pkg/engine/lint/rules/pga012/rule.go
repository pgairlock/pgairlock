// Package pga012 is lint rule PGA012: foreign key added without NOT VALID.
package pga012

import (
	"embed"
	"slices"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA012"

// Fix is the safe alternative reported with each finding.
const Fix = "ADD CONSTRAINT … FOREIGN KEY … NOT VALID (for a new column: add it without REFERENCES first), then VALIDATE CONSTRAINT in a separate transaction; a partitioned table accepts NOT VALID only on PG 18+: before that, add and validate the key on each partition, then add it on the partitioned table"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"adding-foreign-key-constraint"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

func (rule) Check(p plan.Plan) []lint.Finding {
	var out []lint.Finding
	for _, s := range p.Statements {
		// A table created earlier in the file (no subject, or in CreatedHere) has
		// no rows to scan, even when the referenced table exists.
		if s.Kind != parse.KindAlterTable || s.NewTable || !slices.Contains(s.Subjects, s.Table) || slices.Contains(s.CreatedHere, s.Table) {
			continue
		}
		filled := false // the column being added gets values, so its inline foreign key is validated
		for _, c := range s.Alter {
			switch {
			case c.Op == parse.AddColumn:
				filled = c.HasDefault
			case c.Inline && c.Name == "generated":
				filled = true
			case c.Op == parse.AddForeignKey && !c.NotValid && (!c.Inline || filled):
				out = append(out, lint.At(ID, lint.Error, s, "FOREIGN KEY from "+s.Table+" to "+c.RefTable+" without NOT VALID checks every row while holding "+
					string(s.Lock)+" on "+s.Table+" and SHARE ROW EXCLUSIVE on "+c.RefTable+": writes to both tables wait for the whole scan").WithFix(Fix))
			}
		}
	}
	return out
}
