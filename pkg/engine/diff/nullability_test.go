package diff

import (
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"strings"
	"testing"
)

func TestNullability(t *testing.T) {
	for _, tc := range []struct {
		old, next, ddl string
		unknown        int
	}{
		{"int", "int NOT NULL", "SET NOT NULL", 0},
		{"int NOT NULL", "int", "DROP NOT NULL", 0},
		{"int DEFAULT 1", "int DEFAULT 1 NOT NULL", "SET NOT NULL", 0},
		{"int DEFAULT 1", "int DEFAULT 2 NOT NULL", "SET NOT NULL", 1},
		{"int CHECK (a::text <> 'NOT NULL')", "int CHECK (a::text <> 'NOT NULL') NOT NULL", "SET NOT NULL", 0},
	} {
		r := run("CREATE TABLE public.t(a "+tc.old+");", "CREATE TABLE public.t(a "+tc.next+");")
		if got := sqls(r); got != "ALTER TABLE public.t ALTER COLUMN a "+tc.ddl+";\n" || len(r.Unknown) != tc.unknown {
			t.Fatalf("%+v: %s %+v", tc, got, r.Unknown)
		}
		fs := lint.Run(plan.Build(parse.ParseFile("diff.sql", sqls(r))), lint.Rules())
		found := false
		for _, f := range fs {
			found = found || f.Rule == "PGA011"
		}
		if found != strings.HasPrefix(tc.ddl, "SET") {
			t.Fatalf("findings: %+v", fs)
		}
	}
	r := run(`CREATE TABLE public."T"("A" int);`, `CREATE TABLE public."T"("A" bigint NOT NULL);`)
	if got := sqls(r); got != "ALTER TABLE public.\"T\" ALTER COLUMN \"A\" TYPE bigint;\nALTER TABLE public.\"T\" ALTER COLUMN \"A\" SET NOT NULL;\n" || len(r.Unknown) != 0 {
		t.Fatalf("%s %+v", got, r.Unknown)
	}
}
