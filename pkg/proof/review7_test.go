package proof

import (
	"slices"
	"testing"
)

// Regression tests for the seventh review round of PR #41: an attack's
// status is never trusted without its evidence, and a required attack that
// broke is red even when the invariant it names is declared optional.
func TestVerdictBrokeAttackEvidence(t *testing.T) {
	optional := func(p *Proof) {
		p.Invariants = append(p.Invariants, Invariant{ID: "no_invalid_index.public.t", Required: false,
			Status: StatusHeld, Evidence: []string{"O-2"}})
	}
	notRequired := func(p *Proof) {
		st := &p.Change.Statements[0]
		st.Requires = slices.DeleteFunc(slices.Clone(st.Requires), func(s string) bool { return s == "ATK-003" })
	}
	broke := func(evidence ...string) func(p *Proof) {
		return func(p *Proof) {
			p.Observations = append(p.Observations, obsAt("O-3", "invalid_indexes_after_repair", "public.t", -1))
			p.Attacks[0].Status = AttackBroke
			p.Attacks[0].Evidence = evidence
		}
	}
	type tc = struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}
	all := func(fs ...func(p *Proof)) func(p *Proof) {
		return func(p *Proof) {
			for _, f := range fs {
				f(p)
			}
		}
	}
	var cases []tc
	for _, ev := range []struct {
		name     string
		ids      []string
		optional Verdict // verdict when the attack is not required
	}{
		{"empty evidence", nil, VerdictAmber},
		{"nonexistent id", []string{"O-99"}, VerdictAmber},
		{"unusable observation", []string{"O-3"}, VerdictAmber},
		{"valid evidence", []string{"O-2"}, VerdictAmber}, // O-3 (-1) is in the proof: amber, never green
	} {
		cases = append(cases,
			tc{"required attack, optional invariant, " + ev.name, all(optional, broke(ev.ids...)), VerdictRed},
			tc{"attack not required, optional invariant, " + ev.name, all(optional, notRequired, broke(ev.ids...)), ev.optional},
		)
	}
	cases = append(cases,
		// Round 8: a broke attack is never green; here its evidence (0 invalid
		// indexes) even contradicts the break.
		tc{"attack not required, optional invariant, valid evidence, clean proof", all(optional, notRequired, func(p *Proof) {
			p.Attacks[0].Status = AttackBroke
		}), VerdictAmber},
		tc{"attack not required, optional invariant, no evidence, clean proof", all(optional, notRequired, func(p *Proof) {
			p.Attacks[0].Status = AttackBroke
			p.Attacks[0].Evidence = nil
		}), VerdictAmber},
		tc{"attack not required, optional invariant, nonexistent id, clean proof", all(optional, notRequired, func(p *Proof) {
			p.Attacks[0].Status = AttackBroke
			p.Attacks[0].Evidence = []string{"O-99"}
		}), VerdictAmber},
		tc{"required held attack contradicted on optional invariant is red", all(optional, func(p *Proof) {
			p.Observations[1].Value = num(1)
		}), VerdictRed},
	)
	runVerdictCases(t, cases)
}
