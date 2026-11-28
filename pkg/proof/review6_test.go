package proof

import "testing"

// Regression tests for the sixth review round of PR #41: every observation
// in the proof must be usable, not only the ones invariants or attacks cite.
func TestVerdictEveryObservationMustBeUsable(t *testing.T) {
	trialOnly := func(o Observation) func(p *Proof) {
		return func(p *Proof) {
			p.Observations = append(p.Observations, o)
			p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, o.ID)
		}
	}
	failed := obsAt("O-3", "probe_stall_ms", "public.t", 0)
	failed.Value, failed.Error = nil, "probe timed out"
	missing := obsAt("O-3", "probe_stall_ms", "public.t", 0)
	missing.Value = nil
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"trial-only negative value", trialOnly(obsAt("O-3", "probe_stall_ms", "public.t", -1)), VerdictAmber},
		{"trial-only NaN value", func(p *Proof) {
			o := obsAt("O-3", "probe_stall_ms", "public.t", 0)
			o.Value = lit("NaN")
			trialOnly(o)(p)
		}, VerdictAmber},
		{"trial-only failed observation", trialOnly(failed), VerdictAmber},
		{"trial-only null value without error", trialOnly(missing), VerdictAmber},
		{"uncited negative value", func(p *Proof) {
			p.Observations = append(p.Observations, obsAt("O-3", "row_count_after", "public.t", -5))
		}, VerdictAmber},
		{"trial-only usable value stays green", trialOnly(obsAt("O-3", "probe_stall_ms", "public.t", 7)), VerdictGreen},
	})
}
