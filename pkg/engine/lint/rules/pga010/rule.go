// Package pga010 is lint rule PGA010: a DROP and an ADD in one migration that may be a rename.
package pga010

import (
	"embed"
	"fmt"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// ID is the rule id.
const ID = "PGA010"

//go:embed doc.md bad.sql good.sql
var files embed.FS

type rule struct{}

func init() { lint.Register(rule{}) }

func (rule) Version() string { return "1" }

func (rule) ID() string        { return ID }
func (rule) Aliases() []string { return []string{"drop-and-add-may-be-rename"} }

func (rule) Fixtures() lint.Fixtures {
	read := func(n string) string { b, _ := files.ReadFile(n); return string(b) }
	return lint.Fixtures{Doc: read("doc.md"), Bad: read("bad.sql"), Good: read("good.sql")}
}

// Check warns on each ADD COLUMN of a table that also loses a column in the
// file, and on each CREATE TABLE in a schema that also loses a table.
func (rule) Check(p plan.Plan) []lint.Finding {
	droppedCols := map[string][]string{} // table -> dropped columns
	droppedTables := map[string][]string{}
	for _, s := range p.Statements {
		if s.Kind == parse.KindAlterTable && !s.NewTable {
			for _, c := range s.Alter {
				if c.Op == parse.DropColumn {
					droppedCols[s.Table] = append(droppedCols[s.Table], c.Name)
				}
			}
		}
		if s.Operation == plan.DropTableOp && !s.NewTable {
			for _, t := range s.Drop.Names {
				schema, _, _ := strings.Cut(t, ".")
				droppedTables[schema] = append(droppedTables[schema], t)
			}
		}
	}
	var out []lint.Finding
	for _, s := range p.Statements {
		switch {
		case s.Kind == parse.KindAlterTable && len(droppedCols[s.Table]) > 0:
			for _, c := range s.Alter {
				if c.Op == parse.AddColumn && !c.Inline {
					old := droppedCols[s.Table]
					out = append(out, lint.At(ID, lint.Warning, s, fmt.Sprintf(
						"ADD COLUMN %s and DROP COLUMN %s on %s in one migration: if this is a rename, the data is lost; write ALTER TABLE %s RENAME COLUMN %s TO %s",
						c.Name, strings.Join(old, ", "), s.Table, s.Table, old[0], c.Name)))
				}
			}
		// Qualification can be unresolved without making the CREATE form
		// unsupported: a possible-rename warning does not assert identity.
		case s.Kind == parse.KindCreateTable && s.Create != nil && s.Create.Unsupported == "" && !s.Create.Temp && s.Ambiguous == "":
			schema, name, _ := strings.Cut(s.Table, ".")
			if old := droppedTables[schema]; len(old) > 0 {
				out = append(out, lint.At(ID, lint.Warning, s, fmt.Sprintf(
					"CREATE TABLE %s and DROP TABLE %s in one migration: if this is a rename, the data is lost; write ALTER TABLE %s RENAME TO %s",
					s.Table, strings.Join(old, ", "), old[0], name)))
			}
		}
	}
	return out
}
