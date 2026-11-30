package pga001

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

// pgairlock lint plans without a confirmed search_path: unqualified names
// are unresolved and cannot receive a new-table exemption.
func TestNewTableUnconfirmedSearchPathWarns(t *testing.T) {
	p := plan.Build(parse.ParseFile("V1__t.sql", "CREATE TABLE notes (id bigint primary key, body text);\nCREATE INDEX ON notes (body);"))
	if f := (rule{}).Check(p); len(f) != 1 {
		t.Fatalf("unresolved index: want one finding, got %+v", f)
	}
	p = plan.Build(parse.ParseFile("V1__t.sql", "CREATE INDEX ON notes (body);"))
	if f := (rule{}).Check(p); len(f) != 1 {
		t.Fatalf("index on an existing table: want one finding, got %+v", f)
	}
}

// ADD CONSTRAINT … UNIQUE (or PRIMARY KEY) without USING INDEX builds its
// index under ACCESS EXCLUSIVE: a blocking index build like CREATE INDEX.
func TestAddUniqueBuildsIndex(t *testing.T) {
	for _, sql := range []string{
		"ALTER TABLE orders ADD CONSTRAINT orders_code_key UNIQUE (code);",
		"ALTER TABLE orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id);",
	} {
		f := check(sql)
		if len(f) != 1 || !strings.Contains(f[0].Fix, "CONCURRENTLY") || !strings.Contains(f[0].Fix, "USING INDEX") {
			t.Errorf("%q: want one finding whose fix builds the index CONCURRENTLY and attaches it USING INDEX, got %+v", sql, f)
		}
	}
	for _, sql := range []string{
		"ALTER TABLE orders ADD CONSTRAINT orders_code_key UNIQUE USING INDEX orders_code_idx;",
		"CREATE TABLE orders (id bigint, code text);\nALTER TABLE orders ADD CONSTRAINT orders_code_key UNIQUE (code);",
	} {
		if f := check(sql); len(f) != 0 {
			t.Errorf("%q: %+v", sql, f)
		}
	}
}

func TestPrimaryKeyFixEstablishesNotNullBeforeAttach(t *testing.T) {
	f := check("ALTER TABLE public.orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id);")
	if len(f) != 1 {
		t.Fatalf("want one finding, got %+v", f)
	}
	fix := f[0].Fix
	last := -1
	for _, step := range []string{"CHECK (col IS NOT NULL) NOT VALID", "VALIDATE CONSTRAINT", "SET NOT NULL", "PRIMARY KEY USING INDEX"} {
		i := strings.Index(fix, step)
		if i <= last {
			t.Fatalf("fix must establish non-nullness before attaching the primary key; missing or misordered %q: %s", step, fix)
		}
		last = i
	}
}
