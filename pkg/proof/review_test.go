package proof

import (
	"encoding/json"
	"strings"
	"testing"
)

// Regression tests for the independent review of PR #41.

func TestVerdictRequiredInvariantKinds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"required kind has no invariant", func(p *Proof) {
			p.Change.Statements[0].Requires = append(p.Change.Statements[0].Requires, "read_stall_budget")
		}, VerdictAmber},
		{"second subject not covered", func(p *Proof) {
			p.Change.Statements[0].Subjects = []string{"public.t", "public.u"}
		}, VerdictAmber},
		{"covering invariant wrongly marked optional", func(p *Proof) {
			p.Invariants[0].Required = false
			// another required invariant exists, so only the coverage rule can catch it
			p.Invariants = append(p.Invariants, Invariant{ID: "no_invalid_index.public.t", Required: true,
				Status: StatusHeld, Evidence: []string{"O-2"}})
		}, VerdictAmber},
		{"kind required but statement names no subject", func(p *Proof) {
			p.Change.Statements[0].Subjects = nil
		}, VerdictAmber},
		{"every subject covered stays green", func(p *Proof) {
			p.Change.Statements[0].Subjects = []string{"public.t", "public.u"}
			p.Observations = append(p.Observations, Observation{ID: "O-3", Type: "probe_stall_ms", Probe: ProbeWrite,
				Subject: "public.u", Value: num(10), ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('6')})
			p.Invariants = append(p.Invariants, Invariant{ID: "write_stall_budget.public.u", Required: true,
				BudgetMS: i64(200), Status: StatusHeld, Evidence: []string{"O-3"}})
		}, VerdictGreen},
	}
	runVerdictCases(t, tests)
}

func TestVerdictHeldAttackNeedsEvidence(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"held attack with empty evidence", func(p *Proof) { p.Attacks[0].Evidence = nil }, VerdictAmber},
		{"held attack cites missing observation", func(p *Proof) { p.Attacks[0].Evidence = []string{"O-99"} }, VerdictAmber},
		{"held attack cites failed observation", func(p *Proof) {
			p.Observations[1].Value = nil
			p.Observations[1].Error = "probe timed out"
		}, VerdictAmber},
	})
}

func TestVerdictDuplicateObservationIDs(t *testing.T) {
	good := Observation{ID: "O-1", Type: "probe_stall_ms", Probe: ProbeWrite, Subject: "public.t", Value: num(40),
		ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('4')}
	bad := good
	bad.Value = num(5000)
	for name, order := range map[string][]Observation{"good first": {good, bad}, "bad first": {bad, good}} {
		t.Run(name, func(t *testing.T) {
			p := greenProof()
			p.Observations = append(order, p.Observations[1])
			if got := ComputeVerdict(p); got == VerdictGreen {
				t.Fatalf("duplicate observation ids gave green")
			}
			// Round 8: the over-budget copy is a recorded applicable measurement,
			// so the budget is red whichever copy comes first (it was amber).
			if got := ComputeVerdict(p); got != VerdictRed {
				t.Fatalf("got %s, want red regardless of order", got)
			}
			err := ValidateObservations(p)
			if err == nil || !strings.Contains(err.Error(), "O-1") {
				t.Fatalf("ValidateObservations = %v, want duplicate O-1 error", err)
			}
		})
	}
	if err := ValidateObservations(greenProof()); err != nil {
		t.Fatalf("unique ids rejected: %v", err)
	}
}

func TestVerdictBudgetEvidenceMustApply(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"wrong type", func(p *Proof) { p.Observations[0].Type = "replication_lag_ms" }, VerdictAmber},
		{"wrong probe", func(p *Proof) { p.Observations[0].Probe = ProbeRead }, VerdictAmber},
		{"wrong subject", func(p *Proof) { p.Observations[0].Subject = "public.other" }, VerdictAmber},
		{"inapplicable evidence over budget does not break it", func(p *Proof) {
			p.Observations = append(p.Observations, Observation{ID: "O-3", Type: "probe_stall_ms", Probe: ProbeRead,
				Subject: "public.t", Value: num(9000), ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('7')})
			p.Invariants[0].Evidence = []string{"O-1", "O-3"} // supplementary read-probe evidence
		}, VerdictGreen},
		{"applicable evidence over budget still breaks it", func(p *Proof) {
			p.Invariants[0].Evidence = []string{"O-2", "O-1"}
			p.Observations[0].Value = num(201)
		}, VerdictRed},
	})
}

const above2p53 = "9007199254740993" // 2^53 + 1, not representable as float64

func TestAttackParamsPreserveLargeIntegers(t *testing.T) {
	var ap AttackParams
	if err := json.Unmarshal([]byte(`{"seed":`+above2p53+`,"ids":[`+above2p53+`,1]}`), &ap); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(ap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), above2p53) != 2 {
		t.Fatalf("large integer lost in round-trip: %s", out)
	}
}

func TestManifestSHALosslessAttackParams(t *testing.T) {
	sha := func(n string) string {
		m := baseManifest()
		mb, _ := json.Marshal(m)
		var back Manifest
		patched := strings.Replace(string(mb), `"cancel_after_ms":50`, `"cancel_after_ms":`+n, 1)
		if patched == string(mb) {
			t.Fatal("fixture did not contain cancel_after_ms")
		}
		if err := json.Unmarshal([]byte(patched), &back); err != nil {
			t.Fatal(err)
		}
		s, err := back.ManifestSHA()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if sha("9007199254740992") == sha(above2p53) {
		t.Fatal("2^53 and 2^53+1 hash to the same manifest sha")
	}
}

func TestDigestLosslessAttackParams(t *testing.T) {
	digest := func(n string) (string, string) {
		p := greenProof()
		b, _ := json.Marshal(p)
		patched := strings.Replace(string(b), `"cancel_after_ms":50`, `"cancel_after_ms":`+n, 1)
		var back Proof
		if err := json.Unmarshal([]byte(patched), &back); err != nil {
			t.Fatal(err)
		}
		d, err := Digest(back)
		if err != nil {
			t.Fatal(err)
		}
		again, _ := json.Marshal(back)
		return d, string(again)
	}
	d1, _ := digest("9007199254740992")
	d2, body := digest(above2p53)
	if d1 == d2 {
		t.Fatal("2^53 and 2^53+1 give the same proof digest")
	}
	if !strings.Contains(body, above2p53) {
		t.Fatal("proof round-trip lost the large integer")
	}
}

func runVerdictCases(t *testing.T, tests []struct {
	name   string
	mutate func(p *Proof)
	want   Verdict
}) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := greenProof()
			tt.mutate(&p)
			if got, reasons := Evaluate(p); got != tt.want {
				t.Fatalf("verdict = %s, want %s (reasons: %v)", got, tt.want, reasons)
			}
		})
	}
}
