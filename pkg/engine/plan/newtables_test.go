package plan

import (
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

func TestPlan_NewTables(t *testing.T) {
	sql := "CREATE TABLE public.a (id int);\n" +
		"CREATE TABLE IF NOT EXISTS public.b (id int);\n" +
		"DROP TABLE public.c;\nCREATE TABLE public.c (id int);\n" +
		"CREATE TEMP TABLE d (id int);\n"
	got := BuildWith(parse.ParseFile("V1__t.sql", sql), Options{PublicSearchPath: true}).NewTables()
	if !slices.Equal(got, []string{"public.a"}) {
		t.Fatalf("NewTables() = %v, want [public.a] (IF NOT EXISTS and a table dropped first may exist before; a temporary table is not measured)", got)
	}
}
