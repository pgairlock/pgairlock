package proof

import (
	"strings"
	"testing"
)

// Issue #140: no_invalid_index also covers a re-run of the file
// (invalid_indexes_after_rerun). A CREATE INDEX CONCURRENTLY IF NOT EXISTS that
// skips the invalid index left by a cancelled build breaks it, whatever the
// attack's own status says.
func TestNoInvalidIndexCoversTheRerun(t *testing.T) {
	rerun := func(v float64, status AttackStatus) func(p *Proof) {
		return func(p *Proof) {
			p.Observations = append(p.Observations, obsAt("O-4", "invalid_indexes_after_rerun", "public.t", v))
			p.Attacks[0].Evidence = append(p.Attacks[0].Evidence, "O-4")
			p.Attacks[0].Status = status
		}
	}
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"a held attack whose re-run left an invalid index is red", rerun(1, AttackHeld), VerdictRed},
		{"a held attack whose re-run left 0 invalid indexes stays green", rerun(0, AttackHeld), VerdictGreen},
		{"an uncited re-run observation still contradicts held", func(p *Proof) {
			p.Observations = append(p.Observations, obsAt("O-4", "invalid_indexes_after_rerun", "public.t", 2))
		}, VerdictRed},
	})

	p := greenProof()
	rerun(1, AttackBroke)(&p)
	got, reasons := Evaluate(p)
	if got != VerdictRed {
		t.Fatalf("broke on the re-run: verdict = %s, want red (reasons: %v)", got, reasons)
	}
	for _, r := range reasons {
		if strings.Contains(r, "does not show the break") {
			t.Errorf("the re-run observation shows the break, got %q", r)
		}
	}
}
