//go:build integration

package engineadapter

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestMain(m *testing.M) { labtest.Main(m) }

func labEngine(t *testing.T) *Engine {
	t.Helper()
	dsn := labtest.DSN(t)
	ctx := context.Background()
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	if err := golden.EnsureTestTemplate(ctx, a); err != nil {
		t.Fatal(err)
	}
	lc, _ := labtest.Roles(t, a)
	return New(Config{DSN: dsn, Template: golden.TestTemplate, FixtureSeed: int64(golden.TestOptions.Seed), HoldMS: 1500, Roles: RolesFrom(lc),
		Connect: func(ctx context.Context, dsn string) (*pgx.Conn, error) { return pgx.Connect(ctx, dsn) }})
}

var addColumn = store.File{Kind: "V", Name: "V3__col.sql", Transactional: true,
	Body: []byte("SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN note text;\n")}

// The app's flow: Manifest → (store overlays budgets) → Rehearse under that manifest.
func TestManifestThenRehearseIsBoundAndGreen(t *testing.T) {
	e := labEngine(t)
	ctx := context.Background()
	c := change(addColumn)
	m, err := e.Manifest(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"read_stall_budget.public.customer_interactions", "write_stall_budget.public.customer_interactions"} {
		if m.Budgets[id] != 200 {
			t.Fatalf("manifest budgets %v, want 200 for %s", m.Budgets, id)
		}
	}
	if len(m.Attacks) != 2 || m.Attacks[0].ID != "ATK-005a" || m.Attacks[1].ID != "ATK-006" || m.GoldenSchemaSHA == "" || m.ServerVersionNum < 140000 || m.ServerVersionNum >= 190000 {
		t.Fatalf("manifest = %+v", m)
	}
	p, err := e.Rehearse(ctx, c, m)
	if err != nil {
		t.Fatal(err)
	}
	sha, _ := m.ManifestSHA()
	if p.ManifestSHA != sha || p.Change.ID != "CR-7" {
		t.Fatalf("proof not bound to the manifest: %s vs %s, change %s", p.ManifestSHA, sha, p.Change.ID)
	}
	if p.Verdict != proof.VerdictGreen || proof.ComputeVerdict(p) != proof.VerdictGreen {
		_, why := proof.Evaluate(p)
		t.Fatalf("verdict %s: %v", p.Verdict, why)
	}
	// The unqualified customer_interactions is modeled because the adapter's
	// rehearsal confirmed the migration session's search path is {public}.
	confirmed := false
	for _, o := range p.Observations {
		confirmed = confirmed || (o.Type == "search_path_schemas" && o.Subject == "{public}")
	}
	if !confirmed {
		t.Fatal("the adapter's rehearsal did not confirm a {public} search path")
	}
}

// A budget overlaid by the store is the budget the proof is judged by.
func TestOverlaidBudgetIsUsed(t *testing.T) {
	e := labEngine(t)
	ctx := context.Background()
	c := change(addColumn)
	m, err := e.Manifest(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	m.Budgets["write_stall_budget.public.customer_interactions"] = 0
	p, err := e.Rehearse(ctx, c, m)
	if err != nil {
		t.Fatal(err)
	}
	// Under lock_wait/v1 a 0 ms budget is broken by any proven lock wait and can
	// never be held (every upper bound is above 0): either way not green (#98).
	if p.Verdict == proof.VerdictGreen {
		t.Fatalf("a 0 ms write budget cannot be green, verdict %s", p.Verdict)
	}
	found := false
	for _, inv := range p.Invariants {
		if inv.ID == "write_stall_budget.public.customer_interactions" {
			found = true
			if inv.BudgetMS == nil || *inv.BudgetMS != 0 {
				t.Fatalf("invariant budget %v, want 0", inv.BudgetMS)
			}
			if inv.Status == proof.StatusHeld {
				t.Fatalf("a 0 ms write budget was held: %+v", inv)
			}
		}
	}
	if !found {
		t.Fatal("no write_stall_budget invariant for public.customer_interactions")
	}
}

func TestRehearseRefusesAManifestForOtherFiles(t *testing.T) {
	e := labEngine(t)
	ctx := context.Background()
	m, err := e.Manifest(ctx, change(addColumn))
	if err != nil {
		t.Fatal(err)
	}
	other := addColumn
	other.Body = []byte("ALTER TABLE customer_interactions ADD COLUMN other text;\n")
	if _, err := e.Rehearse(ctx, change(other), m); err == nil || !strings.Contains(err.Error(), "manifest files") {
		t.Fatalf("err = %v, want a manifest binding error", err)
	}
}
