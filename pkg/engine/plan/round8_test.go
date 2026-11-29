package plan

import (
	"strings"
	"testing"
)

// Review #141 P1: a tracked index belongs to its table, not to the table's old
// name. After RENAME TO it follows the table; after the table is dropped or
// moved to another schema its owner is no longer known. A later DROP INDEX
// must never be attributed to a new table that took the old name.
func TestPlan_IndexOwnerFollowsTheTable(t *testing.T) {
	const tail = "CREATE TABLE public.orders (id int);\nDROP INDEX public.idx;"
	renamed := build("CREATE INDEX idx ON public.orders (id);\nALTER TABLE public.orders RENAME TO archived_orders;\n" + tail).Statements[3]
	if renamed.Unknown || renamed.NewTable || strings.Join(renamed.Subjects, ",") != "public.archived_orders" || len(renamed.Requires) == 0 {
		t.Errorf("after RENAME TO: drop unknown=%v new=%v subjects=%v requires=%v", renamed.Unknown, renamed.NewTable, renamed.Subjects, renamed.Requires)
	}
	for _, move := range []string{"DROP TABLE public.orders;", "ALTER TABLE public.orders SET SCHEMA archive;"} {
		s := build("CREATE INDEX idx ON public.orders (id);\n" + move + "\n" + tail).Statements[3]
		if !s.Unknown || s.NewTable {
			t.Errorf("after %s: drop unknown=%v new=%v subjects=%v", move, s.Unknown, s.NewTable, s.Subjects)
		}
	}
}
