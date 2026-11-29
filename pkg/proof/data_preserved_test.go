package proof

import "testing"

// data_preserved compares table_checksum_before / table_checksum_after of its
// subject: equal sha → held, different sha → red, missing side → amber.
func TestDataPreservedPredicate(t *testing.T) {
	mk := func(beforeSHA, afterSHA string, withAfter bool) Proof {
		p := greenProof()
		p.Observations = append(p.Observations,
			Observation{ID: "O-3", Type: "table_checksum_before", Subject: "public.t", Value: num(100),
				ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: beforeSHA})
		ev := []string{"O-3"}
		if withAfter {
			p.Observations = append(p.Observations,
				Observation{ID: "O-4", Type: "table_checksum_after", Subject: "public.t", Value: num(100),
					ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: afterSHA})
			ev = append(ev, "O-4")
		}
		p.Invariants = append(p.Invariants, Invariant{ID: "data_preserved.public.t", Required: true, Status: StatusHeld, Evidence: ev})
		return p
	}
	if v, why := Evaluate(mk(sha('a'), sha('a'), true)); v != VerdictGreen {
		t.Errorf("equal checksums: %s %v", v, why)
	}
	if v := ComputeVerdict(mk(sha('a'), sha('b'), true)); v != VerdictRed {
		t.Errorf("different checksums: %s", v)
	}
	if v := ComputeVerdict(mk(sha('a'), "", false)); v != VerdictAmber {
		t.Errorf("missing after checksum: %s", v)
	}
}

// Review #65: two failed checksum queries with the same error text (and so
// the same sha) prove nothing: never green.
func TestDataPreservedErroredChecksumsAreNotHeld(t *testing.T) {
	p := greenProof()
	p.Observations = append(p.Observations,
		Observation{ID: "O-3", Type: "table_checksum_before", Subject: "public.t", Error: "relation does not exist",
			ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('e')},
		Observation{ID: "O-4", Type: "table_checksum_after", Subject: "public.t", Error: "relation does not exist",
			ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: sha('e')})
	p.Invariants = append(p.Invariants, Invariant{ID: "data_preserved.public.t", Required: true, Status: StatusHeld, Evidence: []string{"O-3", "O-4"}})
	if v, why := Evaluate(p); v == VerdictGreen {
		t.Fatalf("errored checksums: %s %v", v, why)
	}
	// A checksum observation without a sha is not a checksum either.
	q := greenProof()
	q.Observations = append(q.Observations,
		Observation{ID: "O-3", Type: "table_checksum_before", Subject: "public.t", Value: num(1),
			ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z"},
		Observation{ID: "O-4", Type: "table_checksum_after", Subject: "public.t", Value: num(1),
			ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z"})
	q.Invariants = append(q.Invariants, Invariant{ID: "data_preserved.public.t", Required: true, Status: StatusHeld, Evidence: []string{"O-3", "O-4"}})
	if v, why := Evaluate(q); v == VerdictGreen {
		t.Fatalf("checksums without sha: %s %v", v, why)
	}
}

// Round-4 #65: the predicate itself never accepts an errored observation as a
// checksum, whatever the caller filtered before (equal error shas, or an
// errored side next to a good one).
func TestDataPreservedPredicateRejectsErroredObservations(t *testing.T) {
	ok := func(id, typ string) Observation {
		return Observation{ID: id, Type: typ, Subject: "public.t", Value: num(1), SHA: sha('a')}
	}
	bad := func(id, typ string) Observation {
		o := ok(id, typ)
		o.Error, o.Value = "relation does not exist", nil
		return o
	}
	for name, ev := range map[string][]Observation{
		"both errored":              {bad("O-1", "table_checksum_before"), bad("O-2", "table_checksum_after")},
		"after errored":             {ok("O-1", "table_checksum_before"), bad("O-2", "table_checksum_after")},
		"one of two afters errored": {ok("O-1", "table_checksum_before"), ok("O-2", "table_checksum_after"), bad("O-3", "table_checksum_after")},
	} {
		red, amber := dataPreserved("data_preserved.public.t", ev)
		if len(red) != 0 || len(amber) == 0 {
			t.Errorf("%s: red=%v amber=%v, want amber", name, red, amber)
		}
	}
}

// An uncited after-checksum that differs must still break data_preserved:
// leaving an unfavourable observation out of the evidence cannot make it hold.
func TestDataPreservedUncitedChecksumCounts(t *testing.T) {
	p := greenProof()
	p.Observations = append(p.Observations,
		Observation{ID: "O-3", Type: "table_checksum_before", Subject: "public.t", Value: num(100),
			ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('a')},
		Observation{ID: "O-4", Type: "table_checksum_after", Subject: "public.t", Value: num(100),
			ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: sha('a')},
		Observation{ID: "O-5", Type: "table_checksum_after", Subject: "public.t", Value: num(100),
			ScheduledAt: "2026-11-28T10:00:02Z", StartedAt: "2026-11-28T10:00:02Z", SHA: sha('b')})
	p.Invariants = append(p.Invariants, Invariant{ID: "data_preserved.public.t", Required: true, Status: StatusHeld, Evidence: []string{"O-3", "O-4"}})
	if v, why := Evaluate(p); v != VerdictRed {
		t.Errorf("uncited differing checksum: %s %v, want red", v, why)
	}
}
