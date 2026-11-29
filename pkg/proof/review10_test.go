package proof

import (
	"slices"
	"strings"
	"testing"
)

// Regression tests for the tenth review round of PR #41.

// DETACH PARTITION ... CONCURRENTLY takes ACCESS EXCLUSIVE on the partition
// (and SHARE UPDATE EXCLUSIVE on the parent); the statement's lock is the
// strongest it takes. Verified on PostgreSQL 17.12 with pg_locks.
func TestVerdictDetachPartitionConcurrentlyLock(t *testing.T) {
	for _, tc := range []struct {
		lock string
		tx   bool
		want Verdict
	}{
		{"ACCESS EXCLUSIVE", false, VerdictGreen},
		{"SHARE UPDATE EXCLUSIVE", false, VerdictRed},
		{"ACCESS EXCLUSIVE", true, VerdictRed}, // refuses a transaction block
	} {
		name := tc.lock
		if tc.tx {
			name += "/transactional"
		}
		t.Run(name, func(t *testing.T) {
			p := greenProof()
			p.Change.Statements[0].Operation = "detach_partition_concurrently"
			p.Change.Statements[0].Lock = tc.lock
			p.Change.Files[0].Transactional = tc.tx
			// ACCESS EXCLUSIVE blocks reads too: the partition's read stall
			// is measured and budgeted, or the proof is amber (unobserved).
			p.Observations = append(p.Observations, Observation{ID: "O-3", Type: "probe_stall_ms", Probe: ProbeRead, Subject: "public.t", Value: num(40),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00.002Z", SHA: sha('4')})
			p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-3")
			p.Invariants = append(p.Invariants, Invariant{ID: "read_stall_budget.public.t", Required: true, BudgetMS: i64(200), Status: StatusHeld, Evidence: []string{"O-3"}})
			wantVerdict(t, p, tc.want)
		})
	}
}

// A held attack without evidence still gets the uncited checks: a recorded
// contradiction is red, next to the "cites no evidence" gap.
func TestVerdictHeldAttackWithoutEvidenceChecksMeasurements(t *testing.T) {
	p := greenProof()
	p.Attacks[0].Evidence = nil // names no_invalid_index.public.t (not declared)
	addObs(obsAt("O-3", "invalid_indexes_after_repair", "public.t", 1))(&p)
	got, reasons := Evaluate(p)
	if got != VerdictRed {
		t.Fatalf("verdict %s, want red (reasons: %v)", got, reasons)
	}
	for _, want := range []string{"cites no evidence", "invalid_indexes_after_repair = 1"} {
		if !slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, want) }) {
			t.Fatalf("no reason containing %q: %v", want, reasons)
		}
	}

	q := greenProof()
	q.Attacks[0].Evidence = nil
	if got, _ := Evaluate(q); got != VerdictAmber {
		t.Fatalf("held attack without evidence and no contradiction: %s, want amber", got)
	}
}
