package plan

import (
	"slices"
	"testing"
)

// Triage #64: a file the scanner cannot read is never an empty, understood plan.
func TestPlan_UnterminatedCommentIsUnknown(t *testing.T) {
	for _, sql := range []string{
		"/* never closed",
		"CREATE INDEX ON customers (name); /* never closed",
		"/* outer /* inner */ still open",
	} {
		p := build(sql)
		if !p.Unknown() {
			t.Errorf("%q: plan not unknown: %+v", sql, p.Statements)
		}
	}
}

// Triage #64: any search_path change leaves later unqualified names unresolved,
// also when it is undone by RESET or rolled back.
func TestPlan_AnySearchPathChangeIsSticky(t *testing.T) {
	for _, sql := range []string{
		"-- pgairlock:no-transaction\nSET search_path = sales;\nBEGIN;\nSET search_path = public;\nRESET search_path;\nROLLBACK;\nCREATE INDEX ON orders (id);",
		"SET search_path = sales;\nRESET search_path;\nCREATE INDEX ON orders (id);",
		"SET search_path = sales;\nRESET ALL;\nCREATE INDEX ON orders (id);",
		"SET search_path TO DEFAULT;\nCREATE INDEX ON orders (id);",
		"-- pgairlock:no-transaction\nBEGIN;\nSET LOCAL search_path = sales;\nROLLBACK;\nCREATE INDEX ON orders (id);",
	} {
		p := build(sql)
		if last := p.Statements[len(p.Statements)-1]; !last.Unknown {
			t.Errorf("%q: final unqualified index is not unknown", sql)
		}
	}
}

// Triage #64: renaming a table created in this file ends the new-table
// exemption for both names (the new name may now be an existing table's, and
// the old name may be taken by a later rename).
func TestPlan_RenameEndsTheNewTableExemption(t *testing.T) {
	p := build("CREATE TABLE fresh (id bigint);\nALTER TABLE fresh RENAME TO scratch;\nALTER TABLE customer_interactions RENAME TO fresh;\nCREATE INDEX ON fresh (kind);")
	idx := p.Statements[3]
	if idx.NewTable || !slices.Contains(idx.Subjects, "public.fresh") || !slices.Contains(idx.Requires, WriteStall) || !slices.Contains(idx.Requires, ATK005b) {
		t.Errorf("index on renamed existing table: new=%v subjects=%v requires=%v", idx.NewTable, idx.Subjects, idx.Requires)
	}
	q := build("CREATE TABLE fresh (id bigint);\nALTER TABLE fresh RENAME TO scratch;\nCREATE INDEX ON scratch (id);")
	if s := q.Statements[2]; s.NewTable || len(s.Subjects) == 0 {
		t.Errorf("index on the renamed new table keeps the exemption: new=%v subjects=%v", s.NewTable, s.Subjects)
	}
}

// Review #64 major: COMMIT AND CHAIN / ROLLBACK AND CHAIN start a new transaction.
func TestPlan_ChainKeepsTheTransaction(t *testing.T) {
	for _, end := range []string{"COMMIT AND CHAIN", "ROLLBACK AND CHAIN"} {
		p := build("-- pgairlock:no-transaction\nBEGIN;\n" + end + ";\nCREATE INDEX CONCURRENTLY ON customers (name);\nCOMMIT;")
		if len(p.Findings) != 1 || !p.Statements[2].InTransaction {
			t.Errorf("%s: findings=%+v inTransaction=%v", end, p.Findings, p.Statements[2].InTransaction)
		}
	}
}
