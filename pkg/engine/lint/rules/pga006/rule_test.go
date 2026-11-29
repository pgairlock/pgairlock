package pga006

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

func TestZeroOrResetDoesNotCount(t *testing.T) {
	for _, sql := range []string{
		"SET lock_timeout = 0;\nALTER TABLE customers ADD COLUMN x int;",
		"SET lock_timeout = '50ms';\nSET lock_timeout TO DEFAULT;\nALTER TABLE customers ADD COLUMN x int;",
	} {
		if len(check(sql)) != 1 {
			t.Errorf("%q: want one finding", sql)
		}
	}
	if f := check("SET LOCAL lock_timeout = '2s';\nCREATE INDEX ON customers (name);"); len(f) != 0 {
		t.Errorf("SET LOCAL before SHARE: %+v", f)
	}
	if f := check("ALTER TABLE customers ADD CONSTRAINT f FOREIGN KEY (id) REFERENCES customers(id) NOT VALID;"); len(f) != 1 {
		t.Errorf("SHARE ROW EXCLUSIVE blocks writes and queues them behind it: want one finding, got %+v", f)
	}
}
