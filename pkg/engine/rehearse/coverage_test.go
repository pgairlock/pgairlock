package rehearse

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// A probes-only trial is evidence for a stall invariant only when its series
// covers the migration window: full coverage within budget is held, a window
// hole (or an empty series, also a gap) is unobserved, so the proof is amber.
func TestStallInvariantNeedsWindowCoverage(t *testing.T) {
	pl := plan.Build(parse.ParseFile("V2__idx.sql", "CREATE INDEX ON customer_interactions (kind);"))
	const id = "write_stall_budget.public.customer_interactions"
	for name, c := range map[string]struct {
		ids  attack.ProbeIDs
		want proof.InvariantStatus
	}{
		"covered within budget": {attack.ProbeIDs{Stall: "O-1", Max: 12, Lock: probe.LockHeld}, proof.StatusHeld},
		"window hole":           {attack.ProbeIDs{Stall: "O-1", Extra: []string{"O-2"}, Max: 12, Gaps: 1, Lock: probe.LockHeld}, proof.StatusUnobserved},
		"lock wait over budget": {attack.ProbeIDs{Stall: "O-1", Max: 900, Lock: probe.LockBroken}, proof.StatusBroken},
	} {
		r := &run{o: Options{BudgetMS: 200}, plan: pl, b: &book{}, perfProbes: map[string]attack.ProbeIDs{"write:public.customer_interactions": c.ids}}
		var got proof.InvariantStatus
		for _, inv := range r.invariants(nil) {
			if inv.ID == id {
				got = inv.Status
			}
		}
		if got != c.want {
			t.Errorf("%s: %s = %s, want %s", name, id, got, c.want)
		}
	}
}
