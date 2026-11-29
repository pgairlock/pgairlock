package plan

import (
	"slices"
	"strings"
	"testing"
)

// Review #141 P1: tracked constraint metadata belongs to the table, not to its
// name. A dropped or re-created table forgets it, a statement the plan does
// not model clears it, and RENAME TO re-points it, so a later DROP CONSTRAINT
// never trusts a stale kind (which could hide the referenced table's locks).
func TestPlan_ConstraintMetadataFollowsTheTable(t *testing.T) {
	const add = "ALTER TABLE public.orders ADD CONSTRAINT c CHECK (id > 0);\n"
	const fk = "CREATE TABLE public.orders (id int, CONSTRAINT c FOREIGN KEY (id) REFERENCES public.customers(id));\n"
	const drop = "ALTER TABLE public.orders DROP CONSTRAINT c;"
	for name, sql := range map[string]string{
		"drop and re-create": add + "DROP TABLE public.orders;\n" + fk + drop,
		"unmodelled":         add + "ALTER TABLE public.orders SET SCHEMA archive;\n" + "ALTER TABLE public.archive_x ADD COLUMN y int;\n" + drop,
		"renamed away":       add + "ALTER TABLE public.orders RENAME TO archived_orders;\n" + "CREATE TABLE IF NOT EXISTS public.orders (id int);\n" + drop,
	} {
		p := build(sql)
		s := p.Statements[len(p.Statements)-1]
		if !s.Unknown && !slices.Contains(s.Subjects, "public.customers") {
			t.Errorf("%s: stale constraint kind trusted: unknown=%v new=%v subjects=%v requires=%v", name, s.Unknown, s.NewTable, s.Subjects, s.Requires)
		}
	}
	renamed := build(add + "ALTER TABLE public.orders RENAME TO archived_orders;\nALTER TABLE public.archived_orders DROP CONSTRAINT c;").Statements[2]
	if renamed.Unknown || strings.Join(renamed.Subjects, ",") != "public.archived_orders" {
		t.Errorf("after RENAME TO: drop unknown=%v subjects=%v", renamed.Unknown, renamed.Subjects)
	}
}

