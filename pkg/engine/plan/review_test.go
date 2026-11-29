package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
)

func build(sql string) Plan { return confirmed(parse.ParseFile("V2__x.sql", sql)) }

// Review #64 B2: VALIDATE CONSTRAINT of a foreign key also locks the
// referenced table. The plan resolves the constraint from an earlier statement;
// an unresolved constraint stays unknown (the proof cannot be green).
func TestPlan_ValidateConstraintResolvesItsKind(t *testing.T) {
	fk := build("ALTER TABLE customer_interactions ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES customers(id) NOT VALID;\n" +
		"ALTER TABLE customer_interactions VALIDATE CONSTRAINT f;").Statements[1]
	if fk.Unknown || fk.Lock != LockShareUpdateExclusive || strings.Join(fk.Subjects, ",") != ci+",public.customers" ||
		strings.Join(fk.Requires, ",") != "read_stall_budget,write_stall_budget,rows_preserved,data_preserved" {
		t.Errorf("FK validate: unknown=%v lock=%q subjects=%v requires=%v", fk.Unknown, fk.Lock, fk.Subjects, fk.Requires)
	}
	check := build("ALTER TABLE customer_interactions ADD CONSTRAINT k CHECK (kind <> '') NOT VALID;\n" +
		"ALTER TABLE customer_interactions VALIDATE CONSTRAINT k;").Statements[1]
	if check.Unknown || check.Lock != LockShareUpdateExclusive || strings.Join(check.Subjects, ",") != ci {
		t.Errorf("CHECK validate: unknown=%v lock=%q subjects=%v", check.Unknown, check.Lock, check.Subjects)
	}
	other := build("ALTER TABLE customers ADD CONSTRAINT f FOREIGN KEY (id) REFERENCES customers(id) NOT VALID;\n" +
		"ALTER TABLE customer_interactions VALIDATE CONSTRAINT f;").Statements[1]
	if !other.Unknown {
		t.Error("a constraint of the same name on another table resolved the validate")
	}
	alone := one(t, "ALTER TABLE customer_interactions VALIDATE CONSTRAINT f")
	if !alone.Unknown || alone.Operation != ValidateConstraintOp || strings.Join(alone.Subjects, ",") != ci {
		t.Errorf("unresolved validate: unknown=%v op=%s subjects=%v", alone.Unknown, alone.Operation, alone.Subjects)
	}
}

// Review #64 B3: CREATE TABLE IF NOT EXISTS succeeds on an existing table, so
// it does not prove the table is new.
func TestPlan_CreateTableIfNotExistsIsNotNew(t *testing.T) {
	p := build("CREATE TABLE IF NOT EXISTS customer_interactions (id bigint);\nCREATE INDEX ON customer_interactions (kind);\nDROP TABLE customer_interactions;")
	idx, drop := p.Statements[1], p.Statements[2]
	if idx.NewTable || !slices.Contains(idx.Requires, WriteStall) || !slices.Contains(idx.Requires, ATK005b) {
		t.Errorf("index after IF NOT EXISTS: new=%v requires=%v", idx.NewTable, idx.Requires)
	}
	if drop.NewTable || strings.Join(drop.Subjects, ",") != ci {
		t.Errorf("drop after IF NOT EXISTS: new=%v subjects=%v", drop.NewTable, drop.Subjects)
	}
}

// Review #64 major 9: NewTable only when every subject is new.
func TestPlan_MixedDropKeepsTheExistingTable(t *testing.T) {
	s := build("CREATE TABLE fresh (id bigint);\nDROP TABLE fresh, customer_interactions;").Statements[1]
	if s.NewTable || strings.Join(s.Subjects, ",") != ci || len(s.Requires) == 0 {
		t.Errorf("mixed drop: new=%v subjects=%v requires=%v", s.NewTable, s.Subjects, s.Requires)
	}
}

// Review #64 B4: identifiers the plan cannot name unambiguously, and
// unqualified names after a search_path change, are unknown.
func TestPlan_AmbiguousRelationsAreUnknown(t *testing.T) {
	for _, sql := range []string{
		`CREATE INDEX ON "a.b" (x)`,
		`ALTER TABLE "sales.x"."orders" ADD COLUMN n int`,
		`DROP TABLE "public.customers"`,
		`ALTER TABLE customers ADD CONSTRAINT f FOREIGN KEY (id) REFERENCES "x.y"(id)`,
	} {
		if s := one(t, sql); !s.Unknown {
			t.Errorf("%s: not unknown (subjects %v)", sql, s.Subjects)
		}
	}
	p := build("SET search_path = sales, public;\nCREATE INDEX ON orders (x);\nCREATE INDEX ON public.customers (name);")
	if !p.Statements[1].Unknown {
		t.Error("unqualified name after SET search_path is not unknown")
	}
	if p.Statements[2].Unknown {
		t.Error("qualified name after SET search_path became unknown")
	}
	q := build("SELECT set_config('search_path', 'sales', false);\nCREATE INDEX ON orders (x);")
	if !q.Statements[0].Unknown {
		t.Error("set_config is not modeled and must stay unknown")
	}
}

// Review #64 B5: inline column constraints are classified, and the forms the
// plan does not model are unknown.
func TestPlan_InlineConstraints(t *testing.T) {
	s := one(t, "ALTER TABLE customer_interactions ADD COLUMN customer_ref bigint REFERENCES customers(id)")
	if s.Unknown || !slices.Contains(s.Subjects, "public.customers") || !slices.Contains(s.Operations, AddFK) {
		t.Errorf("inline REFERENCES: unknown=%v ops=%v subjects=%v", s.Unknown, s.Operations, s.Subjects)
	}
	c := one(t, "ALTER TABLE customer_interactions ADD COLUMN n int CHECK (n > 0)")
	if c.Unknown || !slices.Contains(c.Operations, AddCheckOp) {
		t.Errorf("inline CHECK: unknown=%v ops=%v", c.Unknown, c.Operations)
	}
	for _, sql := range []string{
		"ALTER TABLE customer_interactions ADD COLUMN n int UNIQUE",
		"ALTER TABLE customer_interactions ADD COLUMN n int PRIMARY KEY",
		"ALTER TABLE customer_interactions ADD COLUMN n int GENERATED ALWAYS AS (id * 2) STORED",
		"ALTER TABLE customer_interactions ADD COLUMN n int GENERATED ALWAYS AS IDENTITY",
	} {
		if s := one(t, sql); !s.Unknown {
			t.Errorf("%s: not unknown (ops %v)", sql, s.Operations)
		}
	}
	ct := one(t, "CREATE TABLE notes (id bigint, customer_id bigint REFERENCES customers(id))")
	if ct.Unknown || strings.Join(ct.Subjects, ",") != "public.customers" || !slices.Contains(ct.Requires, WriteStall) {
		t.Errorf("CREATE TABLE … REFERENCES: unknown=%v subjects=%v requires=%v", ct.Unknown, ct.Subjects, ct.Requires)
	}
	tl := one(t, "CREATE TABLE notes (id bigint, customer_id bigint, FOREIGN KEY (customer_id) REFERENCES customers(id))")
	if strings.Join(tl.Subjects, ",") != "public.customers" {
		t.Errorf("table-level FK: subjects=%v", tl.Subjects)
	}
	for _, sql := range []string{
		"CREATE TABLE notes_2026 PARTITION OF notes FOR VALUES FROM (1) TO (10)",
		"CREATE TABLE child () INHERITS (customers)",
	} {
		if s := one(t, sql); !s.Unknown {
			t.Errorf("%s: not unknown", sql)
		}
	}
}

// Review #64 B7: an explicit BEGIN in a no-transaction file opens a transaction.
func TestPlan_ConcurrentlyInsideExplicitBegin(t *testing.T) {
	p := build("-- pgairlock:no-transaction\nBEGIN;\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);\nCOMMIT;\nCREATE INDEX CONCURRENTLY ON customers (name);")
	if len(p.Findings) != 1 || p.Findings[0].Code != "concurrently_in_transaction" || p.Findings[0].Statement != 2 {
		t.Fatalf("findings = %+v", p.Findings)
	}
	if !p.Statements[1].InTransaction || p.Statements[3].InTransaction {
		t.Errorf("transaction state: %v %v", p.Statements[1].InTransaction, p.Statements[3].InTransaction)
	}
}
