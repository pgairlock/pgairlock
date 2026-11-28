package proof

import (
	"slices"
	"strings"
	"testing"
)

// Regression tests for the eighth review round of PR #41: a required budget
// is checked against every applicable measurement in the proof, not only the
// cited ones, and a broke attack is never green.

func stall(id string, probe Probe, subject string, ms float64, lowerBound bool) Observation {
	return Observation{ID: id, Type: "probe_stall_ms", Probe: probe, Subject: subject, Value: num(ms), LowerBound: lowerBound,
		ScheduledAt: "2026-11-28T10:00:01Z", StartedAt: "2026-11-28T10:00:01Z", SHA: sha('9')}
}

func inTrial(o Observation) func(p *Proof) {
	return func(p *Proof) {
		p.Observations = append(p.Observations, o)
		p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, o.ID)
	}
}

func TestVerdictUncitedMeasurementsCount(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"uncited write stall over budget, same probe and subject", inTrial(stall("O-3", ProbeWrite, "public.t", 500, false)), VerdictRed},
		{"uncited over-budget stall listed in no trial still counts", func(p *Proof) {
			p.Observations = append(p.Observations, stall("O-3", ProbeWrite, "public.t", 500, false))
		}, VerdictRed},
		{"uncited lower bound within budget makes it incomplete", inTrial(stall("O-3", ProbeWrite, "public.t", 150, true)), VerdictAmber},
		{"uncited stall within budget", inTrial(stall("O-3", ProbeWrite, "public.t", 150, false)), VerdictGreen},
		{"uncited read stall is not applicable to a write budget", inTrial(stall("O-3", ProbeRead, "public.t", 500, false)), VerdictGreen},
		{"uncited stall on another subject is not applicable", inTrial(stall("O-3", ProbeWrite, "public.u", 500, false)), VerdictGreen},
		{"cited id duplicated by an over-budget stall is not hidden by ambiguity", func(p *Proof) {
			p.Observations = append(p.Observations, stall("O-1", ProbeWrite, "public.t", 500, false))
		}, VerdictRed},
		{"duplicate-id over-budget stall is not hidden by ambiguity", func(p *Proof) {
			p.Observations = append(p.Observations, stall("O-3", ProbeWrite, "public.t", 20, false), stall("O-3", ProbeWrite, "public.t", 500, false))
		}, VerdictRed},
	})

	p := greenProof()
	inTrial(stall("O-3", ProbeWrite, "public.t", 500, false))(&p)
	_, reasons := Evaluate(p)
	if !slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, "O-3") && strings.Contains(r, "not cited") }) {
		t.Fatalf("reasons must name the uncited measurement: %v", reasons)
	}
}

func TestVerdictBrokeAttackRunsPredicate(t *testing.T) {
	// The attack names an optional invariant and no statement requires it:
	// the cases where a self-reported break used to come out green.
	base := func(p *Proof) {
		p.Invariants = append(p.Invariants, Invariant{ID: "no_invalid_index.public.t", Required: false, Status: StatusHeld, Evidence: []string{"O-2"}})
		st := &p.Change.Statements[0]
		st.Requires = slices.DeleteFunc(slices.Clone(st.Requires), func(s string) bool { return s == "ATK-003" })
		p.Attacks[0].Status = AttackBroke
	}
	cases := []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
		reason string
	}{
		{"evidence confirms the break", func(p *Proof) { base(p); p.Observations[1].Value = num(1) }, VerdictAmber,
			"no_invalid_index.public.t broken: O-2 invalid_indexes_after_repair = 1"},
		{"evidence contradicts the break", base, VerdictAmber, "evidence does not show the break"},
		{"evidence of the wrong type", func(p *Proof) { base(p); p.Attacks[0].Evidence = []string{"O-1"} }, VerdictAmber,
			"has no invalid_indexes_after_repair measurement"},
		{"required invariant stays red", func(p *Proof) {
			base(p)
			p.Invariants[len(p.Invariants)-1].Required = true
			p.Observations[1].Value = num(1)
		}, VerdictRed, "attack ATK-003 broke no_invalid_index.public.t"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := greenProof()
			c.mutate(&p)
			got, reasons := Evaluate(p)
			if got != c.want {
				t.Fatalf("verdict = %s, want %s (reasons: %v)", got, c.want, reasons)
			}
			if !slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, c.reason) }) {
				t.Fatalf("no reason containing %q: %v", c.reason, reasons)
			}
		})
	}
}

// A red proof also reports its amber gaps (schema/README.md: the evidence gaps
// of a self-reported break are reported too).
func TestEvaluateRedKeepsAmberReasons(t *testing.T) {
	p := greenProof()
	p.Attacks[0].Status = AttackBroke
	p.Attacks[0].Evidence = nil
	got, reasons := Evaluate(p)
	if got != VerdictRed {
		t.Fatalf("verdict %s", got)
	}
	hasRed := slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, "broke") && !strings.Contains(r, "cites no evidence") })
	hasGap := slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, "cites no evidence") })
	if !hasRed || !hasGap {
		t.Fatalf("red proof must list its red reasons and its evidence gaps: %v", reasons)
	}
}
