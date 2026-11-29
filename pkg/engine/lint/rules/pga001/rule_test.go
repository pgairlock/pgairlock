package pga001

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

func check(sql string) []lint.Finding {
	return rule{}.Check(plan.BuildWith(parse.ParseFile("V1__t.sql", sql), plan.Options{PublicSearchPath: true}))
}

func TestBadAndGood(t *testing.T) {
	fx := rule{}.Fixtures()
	bad := check(fx.Bad)
	if len(bad) == 0 {
		t.Fatal("bad.sql: no finding")
	}
	for _, f := range bad {
		if f.Rule != ID || f.Line == 0 || f.Statement == 0 {
			t.Errorf("finding not located: %+v", f)
		}
	}
	if good := check(fx.Good); len(good) != 0 {
		t.Fatalf("good.sql: %+v", good)
	}
}

func TestNewTableExempt(t *testing.T) {
	if f := check("CREATE TABLE notes (id bigint primary key, body text);\nCREATE INDEX ON notes (body);"); len(f) != 0 {
		t.Fatalf("index on a table created in the same file: %+v", f)
	}
}
