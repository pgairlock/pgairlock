package proof

import "testing"

// A declared row_count_delta is recorded as declared_rows_added or
// declared_rows_removed (non-negative): rows_preserved holds only when
// after = before + added − removed exactly.
func TestVerdictRowsPreservedDeclaredDelta(t *testing.T) {
	counts := func(before, after float64) []Observation {
		return []Observation{obsAt("O-3", "row_count_before", "public.t", before), obsAt("O-4", "row_count_after", "public.t", after)}
	}
	with := func(before, after float64, decl ...Observation) func(p *Proof) {
		ids := []string{"O-3", "O-4"}
		for _, d := range decl {
			ids = append(ids, d.ID)
		}
		return withInvariant("rows_preserved.public.t", ids, append(counts(before, after), decl...)...)
	}
	removed := func(v float64) Observation { return obsAt("O-5", ObsDeclaredRowsRemoved, "public.t", v) }
	added := func(v float64) Observation { return obsAt("O-6", ObsDeclaredRowsAdded, "public.t", v) }
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"exact declared removal holds", with(1000, 990, removed(10)), VerdictGreen},
		{"exact declared addition holds", with(1000, 1010, added(10)), VerdictGreen},
		{"fewer rows removed than declared is red", with(1000, 991, removed(10)), VerdictRed},
		{"more rows removed than declared is red", with(1000, 989, removed(10)), VerdictRed},
		{"declared removal but nothing removed is red", with(1000, 1000, removed(10)), VerdictRed},
		{"declared delta for another table does not excuse", with(1000, 990, obsAt("O-5", ObsDeclaredRowsRemoved, "public.u", 10)), VerdictRed},
		{"two declared deltas for one table are amber", with(1000, 1000, removed(10), added(10)), VerdictAmber},
		{"declared delta with a lower-bound count is amber", func(p *Proof) {
			with(1000, 990, removed(10))(p)
			p.Observations[len(p.Observations)-2].LowerBound = true
		}, VerdictAmber},
		{"uncited declaration never excuses lost rows", func(p *Proof) {
			withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"}, counts(1000, 990)...)(p)
			p.Observations = append(p.Observations, removed(10))
		}, VerdictRed},
	})
}
