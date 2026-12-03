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
	const ae = "read_stall_budget,write_stall_budget,ATK-005a,ATK-006,rows_preserved,data_preserved"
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

// The re-runnable form of a concurrent build drops the index first:
// DROP INDEX CONCURRENTLY IF EXISTS i; CREATE INDEX CONCURRENTLY IF NOT EXISTS i ON t.
// When the catalog confirms that i does not exist before the file
// (IndexesComplete), a re-run's drop can only remove the index this file
// creates, so it locks that table. The rule needs the complete catalog, IF
// EXISTS, a later CREATE INDEX of the same name on one resolved table, and
// nothing in between that makes names unresolved. An existing i keeps its
// real owner, whatever the file creates later.
func TestPlan_DropIfExistsOfAnIndexTheFileCreatesLater(t *testing.T) {
	const nt = "-- pgairlock:no-transaction\n"
	catalog := Options{PublicSearchPath: true, IndexesComplete: true, Indexes: map[string]string{"public.ci_kind_idx": ci}}
	cases := []struct {
		name, sql string
		opts      Options
		op        Operation
		subjects  string
		unknown   bool
	}{
		{"drop-first rerunnable form", nt + "DROP INDEX CONCURRENTLY IF EXISTS q_idx;\nCREATE INDEX CONCURRENTLY IF NOT EXISTS q_idx ON customers (name);",
			catalog, DropIndexConcurrentlyOp, "public.customers", false},
		{"qualified names", nt + "DROP INDEX CONCURRENTLY IF EXISTS public.q_idx;\nCREATE INDEX CONCURRENTLY q_idx ON public.customers (name);",
			Options{IndexesComplete: true}, DropIndexConcurrentlyOp, "public.customers", false},
		{"absence not confirmed by a catalog", nt + "DROP INDEX CONCURRENTLY IF EXISTS q_idx;\nCREATE INDEX CONCURRENTLY IF NOT EXISTS q_idx ON customers (name);",
			Options{PublicSearchPath: true}, DropIndexConcurrentlyOp, "", true},
		{"the name exists on another table", nt + "DROP INDEX CONCURRENTLY IF EXISTS ci_kind_idx;\nCREATE INDEX CONCURRENTLY ci_kind_idx ON customers (name);",
			catalog, DropIndexConcurrentlyOp, ci, false},
		{"without IF EXISTS", nt + "DROP INDEX CONCURRENTLY q_idx;\nCREATE INDEX CONCURRENTLY q_idx ON customers (name);",
			catalog, DropIndexConcurrentlyOp, "", true},
		{"another name later", nt + "DROP INDEX CONCURRENTLY IF EXISTS q_idx;\nCREATE INDEX CONCURRENTLY r_idx ON customers (name);",
			catalog, DropIndexConcurrentlyOp, "", true},
		{"same name on two tables", nt + "DROP INDEX CONCURRENTLY IF EXISTS q_idx;\nCREATE INDEX CONCURRENTLY IF NOT EXISTS q_idx ON customers (name);\nCREATE INDEX CONCURRENTLY IF NOT EXISTS q_idx ON orgs (name);",
			catalog, DropIndexConcurrentlyOp, "", true},
		{"search_path changed before the create", nt + "DROP INDEX CONCURRENTLY IF EXISTS q_idx;\nSET search_path = other;\nCREATE INDEX CONCURRENTLY q_idx ON customers (name);",
			catalog, DropIndexConcurrentlyOp, "", true},
		{"unconfirmed search_path", nt + "DROP INDEX CONCURRENTLY IF EXISTS q_idx;\nCREATE INDEX CONCURRENTLY q_idx ON customers (name);",
			Options{IndexesComplete: true}, DropIndexConcurrentlyOp, "", true},
		{"create only before the drop", nt + "CREATE INDEX CONCURRENTLY IF NOT EXISTS q_idx ON customers (name);\nDROP INDEX CONCURRENTLY IF EXISTS q_idx;",
			catalog, DropIndexConcurrentlyOp, "", true},
	}
	for _, c := range cases {
		p := BuildWith(parse.ParseFile("V.sql", c.sql), c.opts)
		var s *Statement
		for i := range p.Statements {
			if p.Statements[i].Kind == parse.KindDrop {
				s = &p.Statements[i]
			}
		}
		if s == nil {
			t.Fatalf("%s: no drop statement", c.name)
		}
		if s.Unknown != c.unknown || (!c.unknown && (s.Operation != c.op || strings.Join(s.Subjects, ",") != c.subjects)) {
			t.Errorf("%s: got op=%s subjects=%v unknown=%v, want op=%s subjects=%s unknown=%v", c.name, s.Operation, s.Subjects, s.Unknown, c.op, c.subjects, c.unknown)
		}
	}
}
