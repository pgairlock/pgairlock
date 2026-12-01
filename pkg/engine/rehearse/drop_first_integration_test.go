//go:build integration

package rehearse_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// dropStatement returns the proof statement of the file's first DROP INDEX.
func dropStatement(p proof.Proof) *proof.Statement {
	for i, s := range p.Change.Statements {
		if strings.HasPrefix(strings.ToUpper(s.SQL), "DROP INDEX") {
			return &p.Change.Statements[i]
		}
	}
	return nil
}

// The re-runnable drop-first form: the clone's catalog confirms the index does
// not exist yet, so the drop can only remove the index the file creates. It is
// planned on that table instead of being an unmodeled statement.
func TestRehearse_DropFirstFormIsModeled(t *testing.T) {
	const table = "public.customer_interactions"
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "-- pgairlock:no-transaction\n"+
		"DROP INDEX CONCURRENTLY IF EXISTS customer_interactions_kind_idx;\n"+
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS customer_interactions_kind_idx ON customer_interactions (kind);\n")
	for _, n := range p.NotChecked {
		if strings.Contains(n.Why, "not modeled by the plan") {
			t.Fatalf("the drop must be modeled, got not checked: %+v", n)
		}
	}
	d := dropStatement(p)
	if d == nil || !slices.Equal(d.Subjects, []string{table}) {
		t.Fatalf("drop statement %+v, want subjects [%s]", d, table)
	}
	if s := attackStatus(p, "ATK-003"); s != proof.AttackHeld {
		t.Errorf("ATK-003 = %s, want held (the file drops the invalid index before re-creating it)", s)
	}
}

// An index that exists before the file keeps its real owner from the clone's
// catalog, whatever table the file later creates that name on.
func TestRehearse_DropOfAnExistingIndexUsesTheCatalogOwner(t *testing.T) {
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "-- pgairlock:no-transaction\n"+
		"DROP INDEX CONCURRENTLY IF EXISTS customers_pkey;\n"+
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS customers_pkey ON customer_interactions (kind);\n")
	d := dropStatement(p)
	if d == nil || !slices.Equal(d.Subjects, []string{"public.customers"}) {
		t.Fatalf("drop statement %+v, want subjects [public.customers] from the catalog", d)
	}
}
