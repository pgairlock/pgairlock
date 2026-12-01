package plan

import (
	"reflect"
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

func migBatch(path, sql string) script.Batch {
	return script.Parse(script.IssuerMigration, path, path, 1, sql)
}

// lockFacts is what decides how a statement is rehearsed and judged.
type lockFacts struct {
	Operation         Operation
	Lock              Lock
	Subjects          []string
	Requires          []string
	NewTable, Unknown bool
	InTransaction     bool
}

func factsOf(s Statement) lockFacts {
	return lockFacts{s.Operation, s.Lock, s.Subjects, s.Requires, s.NewTable, s.Unknown, s.InTransaction}
}

// sameAsOneFile asserts the script plans every statement as the two
// migrations concatenated into one transactional file would.
func sameAsOneFile(t *testing.T, p Plan, oneFile string) {
	t.Helper()
	want := Build(parse.ParseFile("one.sql", oneFile))
	if len(p.Statements) != len(want.Statements) {
		t.Fatalf("script has %d statements, the one-file plan %d", len(p.Statements), len(want.Statements))
	}
	for i := range want.Statements {
		if got, w := factsOf(p.Statements[i]), factsOf(want.Statements[i]); !reflect.DeepEqual(got, w) {
			t.Errorf("statement %d: %+v, one file: %+v", i+1, got, w)
		}
	}
	if !slices.Equal(p.NewTables(), want.NewTables()) {
		t.Errorf("new tables %v, one file %v", p.NewTables(), want.NewTables())
	}
}

const (
	m1 = "CREATE TABLE public.ledger (id bigint, account bigint);\n"
	m2 = "-- index the new table\nCREATE INDEX ledger_account_idx ON public.ledger (account);\n"
)

// M-AC4: per-migration segments (Flyway default). The COMMIT of segment 1
// keeps the created table, so the index of segment 2 is on a new table.
func TestPlanScript_StateAcrossCommit(t *testing.T) {
	sc := script.Script{Segments: []script.Segment{
		{Tx: true, Batches: []script.Batch{migBatch("V1__ledger.sql", m1)}},
		{Tx: true, Batches: []script.Batch{migBatch("V2__ledger_idx.sql", m2)}},
	}}
	p := BuildScript(sc, Options{})
	sameAsOneFile(t, p, m1+m2)
	idx := p.Statements[1]
	if !idx.NewTable || len(idx.Subjects) != 0 || idx.Unknown {
		t.Fatalf("index after COMMIT: NewTable=%v subjects=%v unknown=%v, want an index on a table created in this change", idx.NewTable, idx.Subjects, idx.Unknown)
	}
	// Each statement names its origin and its position in the script.
	if idx.N != 2 || idx.File != "V2__ledger_idx.sql" || idx.Line != 2 {
		t.Errorf("origin of statement 2: n=%d file=%s line=%d, want 2 V2__ledger_idx.sql 2", idx.N, idx.File, idx.Line)
	}
}

// M-AC4: the same two migrations in one whole-run segment (Drizzle).
func TestPlanScript_StateWithinSegment(t *testing.T) {
	sc := script.Script{Segments: []script.Segment{
		{Tx: true, Batches: []script.Batch{migBatch("0000_ledger.sql", m1), migBatch("0001_ledger_idx.sql", m2)}},
	}}
	p := BuildScript(sc, Options{})
	sameAsOneFile(t, p, m1+m2)
	if idx := p.Statements[1]; !idx.NewTable || len(idx.Subjects) != 0 {
		t.Fatalf("index in the same segment: NewTable=%v subjects=%v", idx.NewTable, idx.Subjects)
	}
}

// Tool-issued SAVEPOINT / RELEASE SAVEPOINT around each migration (MikroORM)
// are no-ops on the success path: nothing after them becomes unknown.
func TestPlanScript_ToolSavepoints(t *testing.T) {
	tool := func(sql string) script.Batch { return script.Parse(script.IssuerTool, "", "", 1, sql) }
	sc := script.Script{Segments: []script.Segment{{Tx: true, Savepoints: script.SavepointsPerMigration, Batches: []script.Batch{
		tool("savepoint trx_1"), migBatch("Migration1.ts", m1), tool("release savepoint trx_1"),
		tool("savepoint trx_2"), migBatch("Migration2.ts", m2), tool("release savepoint trx_2"),
	}}}}
	p := BuildScript(sc, Options{})
	if p.Unknown() {
		t.Fatalf("tool savepoints made the plan unknown: %+v", p.Statements)
	}
	if !p.Statements[0].Tool || p.Statements[1].Tool {
		t.Errorf("issuer not kept: tool=%v,%v", p.Statements[0].Tool, p.Statements[1].Tool)
	}
	if idx := p.Statements[4]; !idx.NewTable || !idx.InTransaction {
		t.Errorf("index after a released savepoint: NewTable=%v InTransaction=%v", idx.NewTable, idx.InTransaction)
	}
	// The same savepoints written inside a migration keep the fail-safe rule.
	written := BuildScript(script.Script{Segments: []script.Segment{{Tx: true, Batches: []script.Batch{
		migBatch("V1.sql", "SAVEPOINT a;\n"+m1+"RELEASE SAVEPOINT a;\n"), migBatch("V2.sql", m2),
	}}}}, Options{})
	if !written.Statements[0].Unknown || !written.Statements[3].Unknown {
		t.Errorf("a SAVEPOINT written in a migration must make it and the rest unknown: %+v", written.Statements)
	}
	// Tool savepoints in a segment that does not declare them are not modelled.
	undeclared := BuildScript(script.Script{Segments: []script.Segment{{Tx: true, Batches: []script.Batch{tool("savepoint x"), migBatch("V1.sql", m1)}}}}, Options{})
	if !undeclared.Statements[1].Unknown {
		t.Errorf("a tool savepoint in a segment without savepoints must fail safe")
	}
}

// A batch of several statements outside a transaction segment runs as one
// implicit transaction: CREATE INDEX CONCURRENTLY in it fails (M-AC2b).
func TestPlanScript_ImplicitBatchTransaction(t *testing.T) {
	cic := "CREATE INDEX CONCURRENTLY ledger_id_idx ON public.ledger (id);\n"
	one := BuildScript(script.Script{Segments: []script.Segment{{Batches: []script.Batch{migBatch("M.ts", m1+cic)}}}}, Options{})
	if !one.Statements[1].InTransaction || len(one.Findings) != 1 || one.Findings[0].Code != "concurrently_in_transaction" {
		t.Fatalf("one batch: InTransaction=%v findings=%+v, want concurrently_in_transaction", one.Statements[1].InTransaction, one.Findings)
	}
	two := BuildScript(script.Script{Segments: []script.Segment{{Batches: []script.Batch{migBatch("M.ts", m1), migBatch("M.ts", cic)}}}}, Options{})
	if two.Statements[1].InTransaction || len(two.Findings) != 0 {
		t.Fatalf("two batches: InTransaction=%v findings=%+v, want autocommit", two.Statements[1].InTransaction, two.Findings)
	}
}

// An explicit BEGIN left open at the end of a segment leaves the following
// segments unknown: the tool's next BEGIN would run inside it.
func TestPlanScript_OpenTransactionAcrossSegments(t *testing.T) {
	p := BuildScript(script.Script{Segments: []script.Segment{
		{Batches: []script.Batch{migBatch("V1.sql", "BEGIN;\n"+m1)}},
		{Tx: true, Batches: []script.Batch{migBatch("V2.sql", m2)}},
	}}, Options{})
	if !p.Statements[2].Unknown {
		t.Fatalf("statement after a segment that left BEGIN open must be unknown: %+v", p.Statements[2])
	}
}

// A single file is a one-segment script: transactional = one tx segment
// with one batch of the whole text, no-transaction = one batch per statement.
func TestScriptFromFile(t *testing.T) {
	tx := parse.ParseFile("V1.sql", "CREATE TABLE public.a (id int);\nCREATE INDEX a_idx ON public.a (id);\n")
	sc := script.FromFile(tx)
	if len(sc.Segments) != 1 || !sc.Segments[0].Tx || len(sc.Segments[0].Batches) != 1 || sc.Segments[0].Batches[0].SQL != tx.Text ||
		len(sc.Segments[0].Batches[0].Statements) != 2 {
		t.Fatalf("transactional file: %+v", sc)
	}
	nt := parse.ParseFile("V2.sql", parse.NoTransactionHeader+"\nSET lock_timeout = '2s';\nCREATE INDEX CONCURRENTLY a_idx ON public.a (id);\n")
	sc = script.FromFile(nt)
	if len(sc.Segments) != 1 || sc.Segments[0].Tx || len(sc.Segments[0].Batches) != 2 {
		t.Fatalf("no-transaction file: %+v", sc)
	}
	for i, b := range sc.Segments[0].Batches {
		if b.SQL != nt.Statements[i].SQL || len(b.Statements) != 1 || b.Statements[0].Origin != (script.Origin{Path: "V2.sql", Line: nt.Statements[i].Line, Migration: "V2.sql"}) {
			t.Errorf("batch %d: %+v", i, b)
		}
	}
	if p := Build(nt); !reflect.DeepEqual(p.Script, sc) {
		t.Errorf("plan does not keep the script it planned")
	}
}
