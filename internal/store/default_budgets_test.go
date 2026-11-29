//go:build integration

package store

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// A budget the project has not configured keeps the engine's default in the
// manifest (the engine evaluates against it), so a real proof carrying that
// default is accepted. A project-configured budget overrides the default. A
// proof with any other budget than the effective one is still refused.
func TestCurrentManifest_UnconfiguredBudgetKeepsTheEngineDefault(t *testing.T) {
	f := newFx(t)
	const unconfigured = "read_stall_budget.public.t" // the fixture configures only budgetKey
	base := baseManifest()
	base.Budgets = map[string]int64{budgetKey: 0, unconfigured: 200}

	linted := func(t *testing.T) Change {
		t.Helper()
		c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "idx", Files: []File{vFile}})
		if err != nil {
			t.Fatal(err)
		}
		if c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := linted(t)
	m, err := f.s.CurrentManifest(f.ctx, c.ID, base)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Budgets[unconfigured]; !ok || got != 200 {
		t.Fatalf("unconfigured budget %s = %d (present %v), want the engine default 200", unconfigured, got, ok)
	}
	if got := m.Budgets[budgetKey]; got != 200 {
		t.Fatalf("configured budget %s = %d, want the project's 200 over the engine's 0", budgetKey, got)
	}

	withBudget := func(t *testing.T, c Change, m proof.Manifest, ms int64) proof.Proof {
		t.Helper()
		p := makeProof(t, c.ID, m, proof.VerdictGreen)
		p.Invariants = append(p.Invariants, proof.Invariant{ID: unconfigured, Required: false, BudgetMS: &ms,
			Status: proof.StatusHeld, Evidence: []string{"O-1"}})
		p.Verdict = proof.ComputeVerdict(p)
		d, err := proof.Digest(p)
		if err != nil {
			t.Fatal(err)
		}
		p.ProofDigest = d
		return p
	}
	if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, withBudget(t, c, m, 200), m); err != nil {
		t.Fatalf("a proof with the engine default budget was refused: %v", err)
	}

	// The #99 rule is not weaker: a looser budget than the effective default is refused.
	c2 := linted(t)
	m2, err := f.s.CurrentManifest(f.ctx, c2.ID, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c2.ID, c2.Version, withBudget(t, c2, m2, 300), m2); err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("a proof with a looser budget than the default was recorded: %v", err)
	}
	if got := f.status(t, c2.ID); got != policy.Linted {
		t.Fatalf("status %s after a refused proof", got)
	}
}
