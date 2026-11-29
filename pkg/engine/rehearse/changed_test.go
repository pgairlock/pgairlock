package rehearse

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func excluded(t *testing.T, sql, column string, before, after []string) string {
	t.Helper()
	p := plan.Build(parse.ParseFile("V.sql", sql))
	decl := []proof.Transformation{{Kind: proof.ColumnChanged, Table: "public.t", Column: column}}
	var out []string
	for _, c := range changedColumns(decl, "public.t", mapColumns(p, "public.t", before, after)) {
		out = append(out, c.String())
	}
	return strings.Join(out, ",")
}

// A column_changed declaration never hides a column the migration loses.
func TestChangedColumns_NeverHidesLostColumn(t *testing.T) {
	got := excluded(t, "ALTER TABLE public.t DROP COLUMN b;", "b", []string{"a", "b"}, []string{"a"})
	if !strings.Contains(got, "b") {
		t.Fatalf("declared column_changed on a dropped column must keep its lost mapping, got %q", got)
	}
}

// One declaration excludes exactly one identity: the column named as before the migration.
func TestChangedColumns_OneIdentityThroughRenames(t *testing.T) {
	got := excluded(t, "ALTER TABLE public.t RENAME COLUMN b TO c;\nALTER TABLE public.t RENAME COLUMN a TO b;", "b",
		[]string{"a", "b"}, []string{"b", "c"})
	if strings.Count(got, ",")+1 != 1 || !strings.HasPrefix(got, "a") {
		t.Fatalf("declaring b must exclude only identity b (now c) and keep a→b, got %q", got)
	}
}
