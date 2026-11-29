package plan

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// Lint plans without a confirmed search_path (Build), so unqualified names are
// unresolved. A table created by an unqualified CREATE TABLE and indexed by an
// unqualified name in the same file, with search_path untouched in between,
// is still the new, empty table: the index build has nothing to protect.
func TestPlan_UnqualifiedCreatedTableIsNew(t *testing.T) {
	p := Build(parse.ParseFile("V1__t.sql", "CREATE TABLE notes (id bigint primary key, body text);\nCREATE INDEX ON notes (body);\nALTER TABLE notes ADD COLUMN x int;"))
	for _, s := range p.Statements[1:] {
		if !s.NewTable {
			t.Errorf("statement %d (%s): want NewTable, got subjects=%v unknown=%v", s.N, s.Operation, s.Subjects, s.Unknown)
		}
		if !s.Unknown {
			t.Errorf("statement %d: an unresolved name must stay unknown for the proof", s.N)
		}
	}
}

// Anything that may change what the unqualified name means ends the exemption.
func TestPlan_UnqualifiedCreatedTableFailSafe(t *testing.T) {
	const create = "CREATE TABLE notes (id bigint primary key, body text);\n"
	for name, sql := range map[string]string{
		"search_path changed": create + "SET search_path = app, public;\nCREATE INDEX ON notes (body);",
		"role changed":        create + "SET ROLE app;\nCREATE INDEX ON notes (body);",
		"qualified create":    "CREATE TABLE app.notes (id bigint);\nCREATE INDEX ON notes (id);",
		"qualified index":     create + "CREATE INDEX ON public.notes (body);",
		"if not exists":       "CREATE TABLE IF NOT EXISTS notes (id bigint);\nCREATE INDEX ON notes (id);",
		"temp table":          "CREATE TEMP TABLE notes (id bigint);\nCREATE INDEX ON notes (id);",
		"renamed":             create + "ALTER TABLE notes RENAME TO old_notes;\nCREATE TABLE IF NOT EXISTS notes (id bigint);\nCREATE INDEX ON notes (id);",
		"catalog name":        "CREATE TABLE pg_class (id bigint);\nCREATE INDEX ON pg_class (id);",
		"with foreign key":    "CREATE TABLE notes (id bigint, c bigint REFERENCES customers(id));\nCREATE INDEX ON notes (c);",
	} {
		p := Build(parse.ParseFile("V1__t.sql", sql))
		if s := p.Statements[len(p.Statements)-1]; s.NewTable {
			t.Errorf("%s: last statement marked NewTable", name)
		}
	}
}
