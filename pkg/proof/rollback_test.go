package proof

import (
	"strings"
	"testing"
)

// ATK-004 invariants: rollback_restores_schema needs schema_diff_objects = 0;
// rollback_restores_data compares its own checksum pair
// (rollback_checksum_reference = rollback_checksum_restored).
func TestRollbackPredicates(t *testing.T) {
	mk := func(diffStatements float64, after string) Proof {
		p := greenProof()
		p.Observations = append(p.Observations,
			Observation{ID: "O-3", Type: "schema_diff_objects", Subject: "public", Value: num(diffStatements),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('c')},
			Observation{ID: "O-4", Type: ObsRollbackChecksumReference, Subject: "public.t", Value: num(10),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('a')},
			Observation{ID: "O-5", Type: ObsRollbackChecksumRestored, Subject: "public.t", Value: num(10),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: after})
		p.Invariants = append(p.Invariants,
			Invariant{ID: "rollback_restores_schema", Required: true, Status: StatusHeld, Evidence: []string{"O-3"}},
			Invariant{ID: "rollback_restores_data.public.t", Required: true, Status: StatusHeld, Evidence: []string{"O-4", "O-5"}})
		return p
	}
	if v, why := Evaluate(mk(0, sha('a'))); v != VerdictGreen {
		t.Errorf("restored: %s %v", v, why)
	}
	if v := ComputeVerdict(mk(2, sha('a'))); v != VerdictRed {
		t.Errorf("schema plan not empty: %s", v)
	}
	if v := ComputeVerdict(mk(0, sha('b'))); v != VerdictRed {
		t.Errorf("data differs: %s", v)
	}
}

// #140: the correctness trial's checksums and ATK-004's measure different
// column sets of the same table. Each invariant is judged only against its
// own pair, cited or not; a mismatch on one side never breaks the other.
func TestRollbackAndDataPreservedSeparate(t *testing.T) {
	mk := func(rollbackAfter string) Proof {
		p := greenProof()
		at := "2026-11-28T10:00:00Z"
		p.Observations = append(p.Observations,
			Observation{ID: "O-3", Type: "table_checksum_before", Subject: "public.t", Value: num(10), ScheduledAt: at, StartedAt: at, SHA: sha('a')},
			Observation{ID: "O-4", Type: "table_checksum_after", Subject: "public.t", Value: num(10), ScheduledAt: at, StartedAt: at, SHA: sha('a')},
			Observation{ID: "O-5", Type: ObsRollbackChecksumReference, Subject: "public.t", Value: num(10), ScheduledAt: at, StartedAt: at, SHA: sha('b')},
			Observation{ID: "O-6", Type: ObsRollbackChecksumRestored, Subject: "public.t", Value: num(10), ScheduledAt: at, StartedAt: at, SHA: rollbackAfter})
		p.Invariants = append(p.Invariants,
			Invariant{ID: "data_preserved.public.t", Required: true, Status: StatusHeld, Evidence: []string{"O-3", "O-4"}},
			Invariant{ID: "rollback_restores_data.public.t", Required: true, Status: StatusHeld, Evidence: []string{"O-5", "O-6"}})
		return p
	}
	if v, why := Evaluate(mk(sha('b'))); v != VerdictGreen {
		t.Fatalf("both pairs equal on their own: %s %v", v, why)
	}
	// An uncited rollback checksum that differs still breaks rollback_restores_data.
	p := mk(sha('c'))
	p.Invariants[len(p.Invariants)-1].Evidence = []string{"O-5"}
	p.Invariants[len(p.Invariants)-1].Status = StatusHeld
	v, why := Evaluate(p)
	if v != VerdictRed {
		t.Fatalf("uncited differing rollback checksum: %s %v", v, why)
	}
	for _, r := range why {
		if strings.Contains(r, "data_preserved") {
			t.Fatalf("a rollback mismatch must not be reported as data_preserved: %v", why)
		}
	}
}
