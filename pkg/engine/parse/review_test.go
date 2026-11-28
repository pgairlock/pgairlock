package parse

import (
	"strings"
	"testing"
)

// Review #64 major 8: block comments nest in Postgres.
func TestNestedBlockCommentIsSkipped(t *testing.T) {
	f := ParseFile("V.sql", "/* outer /* inner */ still outer */ CREATE INDEX ON customers (name);")
	if len(f.Statements) != 1 || !strings.HasPrefix(f.Statements[0].SQL, "CREATE INDEX") {
		t.Fatalf("statements = %+v", f.Statements)
	}
}

// Review #64 B4: relation names keep their components; a component with a dot
// cannot be written as schema.name and is reported.
func TestRelationComponents(t *testing.T) {
	f := ParseFile("V.sql", `CREATE INDEX ON "a.b" (x); CREATE INDEX ON sales.orders (x); CREATE INDEX ON orders (x);`)
	if s := f.Statements[0]; s.Ambiguous == "" {
		t.Errorf("dotted identifier not reported: %+v", s)
	}
	if s := f.Statements[1]; s.Ambiguous != "" || s.Unqualified || s.Table != "sales.orders" {
		t.Errorf("qualified: %+v", s)
	}
	if s := f.Statements[2]; !s.Unqualified || s.Table != "public.orders" {
		t.Errorf("unqualified: %+v", s)
	}
}
