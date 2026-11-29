package plan

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

// DROP INDEX and DROP CONSTRAINT are modeled when the plan knows what they
// lock: the index's table and the constraint's kind (a foreign key also locks
// the referenced table, ACCESS EXCLUSIVE on both, checked on PG 17). That
// knowledge comes from earlier statements of the file or from Options (for
// example the old schema dump in pgairlock diff); otherwise they are unknown.
func TestPlan_DropIndexAndConstraint(t *testing.T) {
	opts := Options{PublicSearchPath: true,
		Indexes:     map[string]string{"public.ci_kind_idx": ci},
		Constraints: map[string]string{ci + ".ci_chk": "", ci + ".ci_fk": "public.customers"}}
	const ae = "read_stall_budget,write_stall_budget,ATK-005a,rows_preserved,data_preserved"
	cases := []struct {
		sql      string
		op       Operation
		lock     Lock
		subjects string
		requires string
	}{
		{"DROP INDEX ci_kind_idx", DropIndexOp, LockAccessExclusive, ci, ae},
		{"DROP INDEX CONCURRENTLY public.ci_kind_idx", DropIndexConcurrentlyOp, LockShareUpdateExclusive, ci, "write_stall_budget,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions DROP CONSTRAINT ci_chk", DropConstraintOp, LockAccessExclusive, ci, ae},
		{"ALTER TABLE ONLY public.customer_interactions DROP CONSTRAINT ci_fk", DropConstraintOp, LockAccessExclusive, ci + ",public.customers", ae},
		{"DROP INDEX other_idx", Unknown, LockNone, "", ""},
		{"DROP INDEX ci_kind_idx CASCADE", DropIndexOp, LockAccessExclusive, ci, ""},
		{"ALTER TABLE customer_interactions DROP CONSTRAINT other", DropConstraintOp, LockAccessExclusive, ci, ""},
		{"ALTER TABLE customer_interactions DROP CONSTRAINT ci_chk CASCADE", DropConstraintOp, LockAccessExclusive, ci, ""},
	}
	for _, c := range cases {
		p := BuildWith(parse.ParseFile("V.sql", c.sql), opts)
		s := p.Statements[0]
		unknown := c.requires == ""
		if s.Unknown != unknown || s.Operation != c.op || s.Lock != c.lock || strings.Join(s.Subjects, ",") != c.subjects ||
			(!unknown && strings.Join(s.Requires, ",") != c.requires) {
			t.Errorf("%s\n got op=%s lock=%q subjects=%v requires=%v unknown=%v", c.sql, s.Operation, s.Lock, s.Subjects, s.Requires, s.Unknown)
		}
	}
}

func TestPlan_DropResolvedFromEarlierStatements(t *testing.T) {
	p := confirmed(parse.ParseFile("V.sql", "CREATE INDEX c_name ON customers (name);\n"+
		"ALTER TABLE customers ADD CONSTRAINT c_fk FOREIGN KEY (org_id) REFERENCES orgs (id);\n"+
		"DROP INDEX c_name;\nALTER TABLE customers DROP CONSTRAINT c_fk;"))
	for i, want := range map[int]string{2: "public.customers", 3: "public.customers,public.orgs"} {
		if s := p.Statements[i]; s.Unknown || strings.Join(s.Subjects, ",") != want {
			t.Errorf("statement %d: unknown=%v subjects=%v, want %s", i+1, s.Unknown, s.Subjects, want)
		}
	}
	p = BuildWith(parse.ParseFile("V.sql", "DROP INDEX CONCURRENTLY public.ci_kind_idx"), Options{Indexes: map[string]string{"public.ci_kind_idx": ci}})
	if len(p.Findings) != 1 || p.Findings[0].Code != "concurrently_in_transaction" {
		t.Errorf("DROP INDEX CONCURRENTLY in a transactional file: findings %+v", p.Findings)
	}
}
