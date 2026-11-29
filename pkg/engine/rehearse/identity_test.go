package rehearse

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

func mapped(t *testing.T, sql string, before, after []string) string {
	t.Helper()
	p := plan.Build(parse.ParseFile("V.sql", sql))
	var out []string
	for _, c := range mapColumns(p, "public.t", before, after) {
		out = append(out, c.String())
	}
	return strings.Join(out, ",")
}

func TestMapColumns(t *testing.T) {
	cases := []struct {
		name, sql     string
		before, after []string
		want          string
	}{
		{"unchanged", "ALTER TABLE t ADD COLUMN z int;", []string{"id", "a"}, []string{"id", "a", "z"}, "id=id,a=a"},
		{"pure rename carries identity", "ALTER TABLE t RENAME COLUMN a TO b;", []string{"id", "a"}, []string{"id", "b"}, "id=id,a=b"},
		{"rename chain", "ALTER TABLE t RENAME COLUMN a TO b; ALTER TABLE t RENAME COLUMN b TO c;", []string{"id", "a"}, []string{"id", "c"}, "id=id,a=c"},
		{"swap by renames", "ALTER TABLE t RENAME COLUMN a TO tmp; ALTER TABLE t RENAME COLUMN b TO a; ALTER TABLE t RENAME COLUMN tmp TO b;",
			[]string{"a", "b"}, []string{"a", "b"}, "a=b,b=a"},
		{"physical reorder keeps identity by name", "SELECT 1;", []string{"id", "a", "b"}, []string{"b", "id", "a"}, "id=id,a=a,b=b"},
		{"dropped and re-added is recreated", "ALTER TABLE t DROP COLUMN a; ALTER TABLE t ADD COLUMN a text;", []string{"id", "a"}, []string{"id", "a"}, "id=id,a~a"},
		{"dropped, not recreated, is lost", "ALTER TABLE t DROP COLUMN a;", []string{"id", "a"}, []string{"id"}, "id=id,a!"},
		{"renamed then dropped is lost", "ALTER TABLE t RENAME COLUMN a TO b; ALTER TABLE t DROP COLUMN b;", []string{"id", "a"}, []string{"id"}, "id=id,a!"},
		{"other tables do not count", "ALTER TABLE other RENAME COLUMN a TO b;", []string{"id", "a"}, []string{"id", "a"}, "id=id,a=a"},
	}
	for _, c := range cases {
		if got := mapped(t, c.sql, c.before, c.after); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
