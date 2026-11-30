package pga010

import (
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"testing"
)

func TestUnresolvedCreateMayBeRename(t *testing.T) {
	for _, tc := range []struct {
		create string
		want   int
	}{
		{"CREATE TABLE audit_events (id int);", 1},
		{"CREATE TABLE audit_events (LIKE audit_log);", 0},
		{"CREATE TABLE audit_events (id int) INHERITS (base);", 0},
		{"CREATE TEMP TABLE audit_events (id int);", 0},
		{"CREATE TABLE audit_events AS SELECT 1 AS id;", 0},
	} {
		p := plan.Build(parse.ParseFile("V.sql", "DROP TABLE audit_log;"+tc.create))
		if f := (rule{}).Check(p); len(f) != tc.want {
			t.Errorf("%s: want %d warnings, got %+v", tc.create, tc.want, f)
		}
		if !p.Statements[1].Unknown {
			t.Error("unresolved create must remain unknown")
		}
	}
}
