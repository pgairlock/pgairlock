package proof

import "testing"

// ATK-004 invariants: rollback_restores_schema needs schema_diff_statements = 0;
// rollback_restores_data compares checksums like data_preserved.
func TestRollbackPredicates(t *testing.T) {
	mk := func(diffStatements float64, after string) Proof {
		p := greenProof()
		p.Observations = append(p.Observations,
			Observation{ID: "O-3", Type: "schema_diff_statements", Subject: "public", Value: num(diffStatements),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('c')},
			Observation{ID: "O-4", Type: "table_checksum_before", Subject: "public.t", Value: num(10),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('a')},
			Observation{ID: "O-5", Type: "table_checksum_after", Subject: "public.t", Value: num(10),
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
