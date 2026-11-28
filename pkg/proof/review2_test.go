package proof

import (
	"encoding/json"
	"testing"
)

// Regression tests for the second independent review of PR #41.

func obsAt(id, typ, subject string, v float64) Observation {
	return Observation{ID: id, Type: typ, Subject: subject, Value: num(v),
		ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('8')}
}

func withInvariant(id string, evidence []string, obs ...Observation) func(p *Proof) {
	return func(p *Proof) {
		p.Observations = append(p.Observations, obs...)
		p.Invariants = append(p.Invariants, Invariant{ID: id, Required: true, Status: StatusHeld, Evidence: evidence})
	}
}

func TestVerdictStallBudgetRequiresBudget(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"over-budget proof with budget removed is not green", func(p *Proof) {
			p.Observations[0].Value = num(1580)
			p.Invariants[0].BudgetMS = nil
		}, VerdictAmber},
	})
}

func TestVerdictNonBudgetPredicates(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"no_invalid_index held with zero count", withInvariant("no_invalid_index.public.t", []string{"O-2"}), VerdictGreen},
		{"no_invalid_index held with nonzero count is red", func(p *Proof) {
			p.Observations[1].Value = num(1)
			withInvariant("no_invalid_index.public.t", []string{"O-2"})(p)
		}, VerdictRed},
		{"no_invalid_index held with unrelated evidence is amber", withInvariant("no_invalid_index.public.t", []string{"O-1"}), VerdictAmber},
		{"no_invalid_index evidence for another subject is amber", withInvariant("no_invalid_index.public.u", []string{"O-2"}), VerdictAmber},
		{"no_invalid_index lower bound zero is amber", func(p *Proof) {
			p.Observations[1].LowerBound = true
			withInvariant("no_invalid_index.public.t", []string{"O-2"})(p)
		}, VerdictAmber},
		{"old_app_queries_ok zero errors", withInvariant("old_app_queries_ok.public.t", []string{"O-3"},
			obsAt("O-3", "old_app_query_errors", "public.t", 0)), VerdictGreen},
		{"old_app_queries_ok errors is red", withInvariant("old_app_queries_ok.public.t", []string{"O-3"},
			obsAt("O-3", "old_app_query_errors", "public.t", 3)), VerdictRed},
		{"rows_preserved equal counts", withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"},
			obsAt("O-3", "row_count_before", "public.t", 1000), obsAt("O-4", "row_count_after", "public.t", 1000)), VerdictGreen},
		{"rows_preserved lost rows is red", withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"},
			obsAt("O-3", "row_count_before", "public.t", 1000), obsAt("O-4", "row_count_after", "public.t", 999)), VerdictRed},
		{"rows_preserved without after count is amber", withInvariant("rows_preserved.public.t", []string{"O-3"},
			obsAt("O-3", "row_count_before", "public.t", 1000)), VerdictAmber},
		{"unsupported kind held is unverified", withInvariant("index_valid.public.t", []string{"O-2"}), VerdictAmber},
	})
}

func TestVerdictTrialObservationIDsResolve(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"trial cites missing O-99", func(p *Proof) {
			p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-99")
		}, VerdictAmber},
		{"trial cites ambiguous id", func(p *Proof) {
			dup := obsAt("O-3", "probe_stall_ms", "public.x", 1)
			p.Observations = append(p.Observations, dup, dup)
			p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-3")
		}, VerdictAmber},
	})
}

func TestCanonicalJSONRejectsTrailingInput(t *testing.T) {
	for name, in := range map[string]string{
		"stray closing bracket": `{}]`,
		"extra value":           `{} {}`,
		"garbage":               `{"a":1} xyz`,
	} {
		t.Run(name, func(t *testing.T) {
			if out, err := CanonicalJSON(json.RawMessage(in)); err == nil {
				t.Fatalf("accepted %q as %s", in, out)
			}
		})
	}
	if _, err := CanonicalJSON(json.RawMessage("{}\n  ")); err != nil {
		t.Fatalf("trailing whitespace rejected: %v", err)
	}
}
