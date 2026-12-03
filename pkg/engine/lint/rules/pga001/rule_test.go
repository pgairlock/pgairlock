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

// pgairlock lint plans without a confirmed search_path: an unqualified name is
// exempt only while it still means the table the file created (#321).
// This test used to require a finding on such an index: the false positive
// that made typical Prisma migrations fail lint.
func TestNewTableUnconfirmedSearchPath(t *testing.T) {
	const create, index = "CREATE TABLE notes (id bigint primary key, body text);\n", "CREATE INDEX ON notes (body);"
	for sql, want := range map[string]int{create + index: 0, create + "SET search_path = app;\n" + index: 1, index: 1} {
		if f := (rule{}).Check(plan.Build(parse.ParseFile("V1__t.sql", sql))); len(f) != want {
			t.Errorf("%q: want %d findings, got %+v", sql, want, f)
		}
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
