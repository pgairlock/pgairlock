package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// #248 (GoCardless): recreating an existing foreign key. Checked on PG 17:
// DROP CONSTRAINT of a foreign key takes ACCESS EXCLUSIVE on both tables, so
// it queues behind a reader of the referenced table (ATK-005a on both); ADD
// FOREIGN KEY, validated or NOT VALID, takes SHARE ROW EXCLUSIVE on both,
// which does not conflict with ACCESS SHARE, so it requires only write
// budgets and no lock convoy behind a reader.
func TestPlan_RecreateExistingForeignKey(t *testing.T) {
	const ref = "public.customers"
	opts := Options{PublicSearchPath: true, Constraints: map[string]string{ci + ".old_fk": ref}}
	for _, notValid := range []string{"", " NOT VALID"} {
		p := BuildWith(parse.ParseFile("V.sql", "ALTER TABLE customer_interactions DROP CONSTRAINT old_fk;\n"+
			"ALTER TABLE customer_interactions ADD CONSTRAINT new_fk FOREIGN KEY (customer_id) REFERENCES customers (id)"+notValid+";"), opts)
		drop, add := p.Statements[0], p.Statements[1]
		if drop.Unknown || drop.Operation != DropConstraintOp || drop.Lock != LockAccessExclusive ||
			strings.Join(drop.Subjects, ",") != ci+","+ref || !slices.Contains(drop.Requires, ATK005a) || !slices.Contains(drop.Requires, ReadStall) {
			t.Errorf("drop: %+v", drop)
		}
		if add.Unknown || add.Lock != LockShareRowExclusive || strings.Join(add.Subjects, ",") != ci+","+ref ||
			slices.Contains(add.Requires, ATK005a) || slices.Contains(add.Requires, ReadStall) || !slices.Contains(add.Requires, WriteStall) {
			t.Errorf("add%s: %+v", notValid, add)
		}
	}
}
