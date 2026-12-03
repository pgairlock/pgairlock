package plan

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

const ci = "public.customer_interactions"

// confirmed builds the plan as rehearsal does after confirming that
// current_schemas(false) is exactly {public}: unqualified names are public.
func confirmed(f parse.File) Plan { return BuildWith(f, Options{PublicSearchPath: true}) }

func one(t *testing.T, sql string) Statement {
	t.Helper()
	p := confirmed(parse.ParseFile("V2__x.sql", sql))
	if len(p.Statements) != 1 {
		t.Fatalf("%q: %d statements", sql, len(p.Statements))
	}
	return p.Statements[0]
}

// R-AC19: one case per row of the operation table, plus unknown.
func TestPlan_OperationTable(t *testing.T) {
	cases := []struct {
		sql      string
		op       Operation
		lock     Lock
		subjects string
		requires string
	}{
		{"CREATE INDEX ON customer_interactions (kind)", CreateIndex, LockShare, ci,
			"write_stall_budget,ATK-005b,ATK-006,rows_preserved,data_preserved"},
		{"CREATE INDEX CONCURRENTLY ON customer_interactions (kind)", CreateIndexConcurrently, LockShareUpdateExclusive, ci,
			"write_stall_budget,ATK-003,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD COLUMN note text", AddColumnOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD COLUMN n int NOT NULL DEFAULT 0", AddColumnOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD COLUMN n int NOT NULL", AddColumnNotNullNoDefault, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-001,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ALTER COLUMN body SET NOT NULL", SetNotNullOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-001,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD CONSTRAINT k CHECK (kind <> '')", AddCheckOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD CONSTRAINT k CHECK (kind <> '') NOT VALID", AddCheckNotValid, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id)", AddFK, LockShareRowExclusive,
			ci + ",public.customers", "write_stall_budget,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID", AddFKNotValid, LockShareRowExclusive,
			ci + ",public.customers", "write_stall_budget,ATK-006,rows_preserved,data_preserved"},
		// validate_constraint: TestPlan_ValidateConstraintResolvesItsKind (it needs the ADD CONSTRAINT before it).
		{"ALTER TABLE customers RENAME COLUMN name TO full_name", RenameOp, LockAccessExclusive, "public.customers",
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-001,ATK-004,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions DROP COLUMN body", DropColumnOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-001,ATK-004,ATK-006,rows_preserved,data_preserved"},
		{"DROP TABLE customer_interactions", DropTableOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-001,ATK-004,ATK-006,rows_preserved,data_preserved"},
		{"ALTER TABLE customer_interactions ALTER COLUMN kind TYPE varchar(20)", AlterTypeOp, LockAccessExclusive, ci,
			"read_stall_budget,write_stall_budget,ATK-005a,ATK-001,ATK-004,ATK-006,rows_preserved,data_preserved"},
		// DELETE and UPDATE: measured by the correctness trial, still unknown
		// (cascades and triggers are not modeled), so never green.
		{"UPDATE customers SET name = upper(name)", Unknown, LockNone, "public.customers", "rows_preserved,data_preserved"},
		{"DELETE FROM customer_interactions WHERE id % 10 = 0", Unknown, LockNone, ci, "rows_preserved,data_preserved"},
		{"INSERT INTO customers (id) VALUES (1)", Unknown, LockNone, "", ""},
		{"THIS IS NOT SQL", Unknown, LockNone, "", ""},
	}
	for _, c := range cases {
		s := one(t, c.sql)
		if s.Operation != c.op || s.Lock != c.lock || strings.Join(s.Subjects, ",") != c.subjects || strings.Join(s.Requires, ",") != c.requires {
			t.Errorf("%s\n got op=%s lock=%q subjects=%v requires=%v\nwant op=%s lock=%q subjects=%s requires=%s",
				c.sql, s.Operation, s.Lock, s.Subjects, s.Requires, c.op, c.lock, c.subjects, c.requires)
		}
		if (c.op == Unknown) != s.Unknown {
			t.Errorf("%s: Unknown = %v", c.sql, s.Unknown)
		}
	}
}

func TestPlan_UtilityStatementsRequireNothing(t *testing.T) {
	p := confirmed(parse.ParseFile("V.sql", "BEGIN; SET lock_timeout = '50ms'; COMMIT;"))
	for _, s := range p.Statements {
		if s.Unknown || len(s.Requires) != 0 || len(s.Subjects) != 0 {
			t.Errorf("%s: %+v", s.SQL, s)
		}
	}
	if p.Statements[0].Operation != TransactionOp || p.Statements[1].Operation != SetOp {
		t.Errorf("ops: %s %s", p.Statements[0].Operation, p.Statements[1].Operation)
	}
}

func TestPlan_TableCreatedInSameFileNeedsNoProbes(t *testing.T) {
	p := confirmed(parse.ParseFile("V.sql", "CREATE TABLE notes (id bigint primary key, body text); CREATE INDEX ON notes (body); ALTER TABLE notes ADD COLUMN x int;"))
	for _, s := range p.Statements[1:] {
		if len(s.Requires) != 0 || !s.NewTable {
			t.Errorf("%s: requires %v on a table created in this file", s.SQL, s.Requires)
		}
	}
}

func TestPlan_MultipleSubcommandsUnion(t *testing.T) {
	s := one(t, "ALTER TABLE customer_interactions ADD COLUMN a text, ALTER COLUMN body SET NOT NULL")
	if s.Operation != "add_column+set_not_null" || s.Lock != LockAccessExclusive {
		t.Fatalf("op=%s lock=%s", s.Operation, s.Lock)
	}
	if strings.Join(s.Requires, ",") != "read_stall_budget,write_stall_budget,ATK-005a,ATK-006,ATK-001,rows_preserved,data_preserved" {
		t.Fatalf("requires = %v", s.Requires)
	}
}

func TestPlan_ConcurrentlyInTransactionalFileIsAFinding(t *testing.T) {
	p := confirmed(parse.ParseFile("V.sql", "CREATE INDEX CONCURRENTLY ON customer_interactions (kind);"))
	if len(p.Findings) != 1 || p.Findings[0].Code != "concurrently_in_transaction" || p.Findings[0].Statement != 1 {
		t.Fatalf("findings = %+v", p.Findings)
	}
	q := confirmed(parse.ParseFile("V.sql", "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);"))
	if len(q.Findings) != 0 || q.File.Transactional {
		t.Fatalf("no-transaction file: findings = %+v transactional=%v", q.Findings, q.File.Transactional)
	}
}

func TestPlan_ProofStatement(t *testing.T) {
	p := confirmed(parse.ParseFile("V2__idx.sql", "CREATE INDEX ON customer_interactions (kind);"))
	ps := p.Statements[0].Proof()
	if ps.File != "V2__idx.sql" || ps.N != 1 || ps.Operation != "create_index" || ps.Lock != "SHARE" || ps.Subjects[0] != ci {
		t.Fatalf("proof statement = %+v", ps)
	}
	if p.Unknown() {
		t.Fatal("plan without unknown statements reported unknown")
	}
	if !confirmed(parse.ParseFile("V.sql", "THIS IS NOT SQL")).Unknown() {
		t.Fatal("unknown statement not reported")
	}
}
