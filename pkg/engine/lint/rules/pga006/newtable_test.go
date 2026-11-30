package pga006

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// A table created earlier in the same file is new and empty and nobody else
// uses it: a lock on it queues behind nothing, so no lock_timeout is needed,
// when qualification is explicit or the public search path is confirmed.
func TestNewTableExempt(t *testing.T) {
	for _, sql := range []string{
		"CREATE TABLE public.notes (id bigint, body text);\nCREATE INDEX ON public.notes (body);",
		"CREATE TABLE notes (id bigint, body text);\nCREATE INDEX ON notes (body);\nALTER TABLE notes ADD COLUMN x int;",
	} {
		if f := (rule{}).Check(plan.BuildWith(parse.ParseFile("V1__t.sql", sql), plan.Options{PublicSearchPath: true})); len(f) != 0 {
			t.Errorf("%q: %+v", sql, f)
		}
	}
	if f := (rule{}).Check(plan.Build(parse.ParseFile("V1__t.sql", "CREATE INDEX ON notes (body);"))); len(f) != 1 {
		t.Errorf("existing table: want one finding, got %+v", f)
	}
}

func TestUnresolvedForeignKeyStillNeedsBudget(t *testing.T) {
	p := plan.Build(parse.ParseFile("V.sql", "CREATE TABLE notes (id int PRIMARY KEY); ALTER TABLE notes ADD FOREIGN KEY (id) REFERENCES public.notes(id);"))
	if f := (rule{}).Check(p); len(f) != 1 {
		t.Fatalf("want PGA006, got %+v", f)
	}
}
