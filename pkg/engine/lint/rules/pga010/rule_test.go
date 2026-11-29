package pga010

import (
	"strings"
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
	if len(bad) != 1 || bad[0].Rule != ID || bad[0].Severity != lint.Warning || bad[0].Statement != 3 ||
		!strings.Contains(bad[0].Message, "RENAME COLUMN name TO full_name") {
		t.Fatalf("bad.sql: %+v", bad)
	}
	if good := check(fx.Good); len(good) != 0 {
		t.Fatalf("good.sql: %+v", good)
	}
}

func TestTableDropAndCreate(t *testing.T) {
	f := check("DROP TABLE public.audit_log;\nCREATE TABLE public.audit_events (id int);\nCREATE TABLE other.t (id int);")
	if len(f) != 1 || f[0].Statement != 2 || !strings.Contains(f[0].Message, "ALTER TABLE public.audit_log RENAME TO audit_events") {
		t.Fatalf("findings: %+v", f)
	}
	// A column of a table created in the same file holds no data.
	if f := check("CREATE TABLE t (a int);\nALTER TABLE t DROP COLUMN a;\nALTER TABLE t ADD COLUMN b int;"); len(f) != 0 {
		t.Fatalf("new table: %+v", f)
	}
}
