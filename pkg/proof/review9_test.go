package proof

import (
	"slices"
	"strings"
	"testing"
)

// Regression tests for the ninth review round of PR #41: every required
// invariant, not only stall budgets, is checked against every applicable
// observation in the proof, cited or not; and an invariant without evidence is
// still checked against the measurements that exist.

func requireInvariant(id string, evidence ...string) func(p *Proof) {
	return func(p *Proof) {
		p.Invariants = append(p.Invariants, Invariant{ID: id, Required: true, Status: StatusHeld, Evidence: evidence})
	}
}

func addObs(os ...Observation) func(p *Proof) {
	return func(p *Proof) { p.Observations = append(p.Observations, os...) }
}

func both(fs ...func(p *Proof)) func(p *Proof) {
	return func(p *Proof) {
		for _, f := range fs {
			f(p)
		}
	}
}

func TestVerdictUncitedPredicateObservations(t *testing.T) {
	rows := addObs(obsAt("O-4", "row_count_before", "public.t", 100), obsAt("O-5", "row_count_after", "public.t", 100))
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"cited zero, uncited nonzero invalid-index count on the same subject",
			both(requireInvariant("no_invalid_index.public.t", "O-2"), addObs(obsAt("O-3", "invalid_indexes_after_repair", "public.t", 1))), VerdictRed},
		{"uncited nonzero count on another subject does not apply",
			both(requireInvariant("no_invalid_index.public.t", "O-2"), addObs(obsAt("O-3", "invalid_indexes_after_repair", "public.u", 1))), VerdictGreen},
		{"uncited zero count agrees",
			both(requireInvariant("no_invalid_index.public.t", "O-2"), addObs(obsAt("O-3", "invalid_indexes_after_repair", "public.t", 0))), VerdictGreen},
		{"cited id duplicated by a nonzero count",
			both(requireInvariant("no_invalid_index.public.t", "O-2"), addObs(obsAt("O-2", "invalid_indexes_after_repair", "public.t", 1))), VerdictRed},
		{"uncited old-app query errors",
			both(requireInvariant("old_app_queries_ok.public.t", "O-6"), addObs(obsAt("O-6", "old_app_query_errors", "public.t", 0),
				obsAt("O-7", "old_app_query_errors", "public.t", 3))), VerdictRed},
		{"contradictory uncited row count",
			both(requireInvariant("rows_preserved.public.t", "O-4", "O-5"), rows, addObs(obsAt("O-6", "row_count_after", "public.t", 99))), VerdictRed},
		{"agreeing row counts, cited",
			both(requireInvariant("rows_preserved.public.t", "O-4", "O-5"), rows), VerdictGreen},
		// The held attack names no_invalid_index.public.t (not declared) and cites O-2 = 0.
		{"held attack contradicted by an uncited count", addObs(obsAt("O-3", "invalid_indexes_after_repair", "public.t", 1)), VerdictRed},
		{"invariant citing unrelated evidence stays amber when a measurement exists elsewhere",
			requireInvariant("no_invalid_index.public.t", "O-1"), VerdictAmber},
	})
}

func TestVerdictEmptyEvidenceStillChecksMeasurements(t *testing.T) {
	p := greenProof()
	p.Invariants[0].Evidence = nil
	inTrial(stall("O-3", ProbeWrite, "public.t", 500, false))(&p)
	got, reasons := Evaluate(p)
	if got != VerdictRed {
		t.Fatalf("verdict %s, want red (reasons: %v)", got, reasons)
	}
	for _, want := range []string{"has no evidence", "not cited"} {
		if !slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, want) }) {
			t.Fatalf("no reason containing %q: %v", want, reasons)
		}
	}

	q := greenProof()
	q.Invariants = append(q.Invariants, Invariant{ID: "no_invalid_index.public.t", Required: true, Status: StatusHeld})
	addObs(obsAt("O-3", "invalid_indexes_after_repair", "public.t", 2))(&q)
	if got, reasons := Evaluate(q); got != VerdictRed {
		t.Fatalf("predicate with no evidence and a nonzero count: %s (reasons: %v)", got, reasons)
	}
}
