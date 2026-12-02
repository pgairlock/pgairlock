package proof

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/schema"
)

// lockObs is a probe_lock_wait_ms observation of the write probe on public.t.
func lockObs(id string, lower, upper float64, complete bool) Observation {
	o := Observation{ID: id, Type: ObsProbeLockWait, Probe: ProbeWrite, Subject: "public.t", Value: num(lower),
		ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00.002Z", SHA: sha('7'),
		LowerBoundMS: num(lower), UpperBoundMS: num(upper), CumulativeMS: num(lower),
		PollMS: &PollMS{Median: "5", Max: "9"}, Coverage: CoverageComplete}
	if !complete {
		o.Coverage, o.CoverageReason = CoverageIncomplete, "probe reconnected mid-window"
	}
	return o
}

// lockProof is greenProof judged under lock_wait/v1: the write budget (200 ms)
// cites the total latency O-1 (40 ms) and the lock wait O-3 ([12, 18] ms).
func lockProof() Proof {
	p := greenProof()
	p.Evaluation = EvalLockWaitV1
	p.Observations = append(p.Observations, lockObs("O-3", 12, 18, true))
	p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-3")
	p.Invariants[0].Evidence = []string{"O-1", "O-3"}
	return p
}

func obsByID(p *Proof, id string) *Observation {
	for i := range p.Observations {
		if p.Observations[i].ID == id {
			return &p.Observations[i]
		}
	}
	panic(id)
}

func TestEvaluate_LockWaitV1(t *testing.T) {
	setLock := func(lower, upper float64, complete bool) func(*Proof) {
		return func(p *Proof) { *obsByID(p, "O-3") = lockObs("O-3", lower, upper, complete) }
	}
	cases := []struct {
		name   string
		mutate func(*Proof)
		want   Verdict
		reason string // substring of some reason
	}{
		{"held within budget", func(*Proof) {}, VerdictGreen, ""},
		{"broken by lower bound", setLock(250, 260, true), VerdictRed, "lock wait ≥ 250 ms"},
		{"straddling is unobserved", setLock(150, 230, true), VerdictAmber, "between 150 and 230 ms"},
		{"incomplete coverage over budget by total latency is unobserved", setLock(10, 350, false), VerdictAmber, "coverage is incomplete: probe reconnected"},
		// 2026-12-02: with incomplete coverage the writer sets upper to the
		// sample's total latency; a lock wait never exceeds it, so within the
		// budget the budget is proven held.
		{"incomplete coverage within budget by total latency is held", setLock(10, 40, false), VerdictGreen, ""},
		{"proven break survives incomplete coverage", setLock(250, 60000, false), VerdictRed, "lock wait ≥ 250 ms"},
		{"sampler error is unobserved", func(p *Proof) {
			o := obsByID(p, "O-3")
			*o = Observation{ID: "O-3", Type: ObsProbeLockWait, Probe: ProbeWrite, Subject: "public.t",
				ScheduledAt: o.ScheduledAt, StartedAt: o.StartedAt, SHA: o.SHA, Error: "lock sampler dropped: connection reset"}
		}, VerdictAmber, "lock sampler dropped"},
		{"proven break survives a sampler error", func(p *Proof) {
			obsByID(p, "O-3").Error = "lock sampler dropped after the break"
			*obsByID(p, "O-3").LowerBoundMS = "250"
		}, VerdictRed, "lock wait ≥ 250 ms"},
		{"total latency over budget without lock wait holds", func(p *Proof) {
			obsByID(p, "O-1").Value = num(350)
		}, VerdictGreen, ""},
		{"timeout without proven lock wait is unobserved", func(p *Proof) {
			o := obsByID(p, "O-1")
			o.Value, o.LowerBound = num(60000), true
		}, VerdictAmber, "elapsed time is not lock time"},
		{"timeout with proven lock wait is broken", func(p *Proof) {
			o := obsByID(p, "O-1")
			o.Value, o.LowerBound = num(60000), true
			setLock(250, 60000, true)(p)
		}, VerdictRed, "lock wait ≥ 250 ms"},
		{"stall invariant without lock-wait evidence", func(p *Proof) {
			p.Invariants[0].Evidence = []string{"O-1"}
		}, VerdictAmber, "no usable probe_lock_wait_ms"},
		{"no lock-wait observation at all", func(p *Proof) {
			p.Observations = slices.DeleteFunc(p.Observations, func(o Observation) bool { return o.ID == "O-3" })
			p.Trials[0].ObservationIDs = slices.DeleteFunc(p.Trials[0].ObservationIDs, func(id string) bool { return id == "O-3" })
			p.Invariants[0].Evidence = []string{"O-1"}
		}, VerdictAmber, "no usable probe_lock_wait_ms"},
		{"uncited lock wait over budget is broken", func(p *Proof) {
			p.Observations = append(p.Observations, lockObs("O-4", 250, 260, true))
			p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-4")
		}, VerdictRed, "O-4 (not cited)"},
		{"uncited incomplete lock wait is unobserved", func(p *Proof) {
			p.Observations = append(p.Observations, lockObs("O-4", 1, 350, false))
			p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-4")
		}, VerdictAmber, "O-4 (not cited)"},
		// Review of #287: lock-wait evidence of one trial does not cover another
		// trial's probe series on the same table.
		{"second trial without lock-wait evidence is unobserved", func(p *Proof) {
			o5 := *obsByID(p, "O-1")
			o5.ID = "O-5"
			p.Observations = append(p.Observations, o5)
			t2 := p.Trials[0]
			t2.Clone, t2.ObservationIDs = t2.Clone+"_2", []string{"O-5"}
			p.Trials = append(p.Trials, t2)
		}, VerdictAmber, "O-5 has no probe_lock_wait_ms in its trial"},
		{"value must repeat lower_bound_ms", func(p *Proof) {
			obsByID(p, "O-3").Value = num(0)
		}, VerdictAmber, "value 0 is not its lower_bound_ms 12"},
		{"upper below lower is unusable", setLock(30, 20, true), VerdictAmber, "upper_bound_ms 20 is below lower_bound_ms 30"},
		{"unknown evaluation mode", func(p *Proof) { p.Evaluation = "lock_wait/v9" }, VerdictAmber, `evaluation mode "lock_wait/v9" is unknown`},
		{"total_latency/v1 judges total latency", func(p *Proof) {
			p.Evaluation = EvalTotalLatencyV1
			obsByID(p, "O-1").Value = num(350)
		}, VerdictRed, "O-1 is 350 ms, budget 200 ms"},
		{"absent mode judges total latency, never inferred from lock evidence", func(p *Proof) {
			p.Evaluation = ""
			obsByID(p, "O-1").Value = num(350)
		}, VerdictRed, "O-1 is 350 ms, budget 200 ms"},
		{"held attack on the stall budget is judged on lock waits", func(p *Proof) {
			p.Attacks = append(p.Attacks, Attack{ID: "ATK-005b", Origin: OriginCatalog, Params: AttackParams{},
				Status: AttackHeld, Invariant: "write_stall_budget.public.t", Evidence: []string{"O-3"},
				Report: "Ran the migration under load, expected writes within budget, got 18 ms."})
			setLock(250, 260, true)(p)
			p.Invariants[0].Evidence = []string{"O-1"}
		}, VerdictRed, "attack ATK-005b (held, write_stall_budget.public.t) broken: O-3 lock wait ≥ 250 ms"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := lockProof()
			c.mutate(&p)
			got, reasons := Evaluate(p)
			if got != c.want {
				t.Fatalf("verdict %s, want %s; reasons %q", got, c.want, reasons)
			}
			if c.reason != "" && !slices.ContainsFunc(reasons, func(r string) bool { return strings.Contains(r, c.reason) }) {
				t.Fatalf("no reason contains %q: %q", c.reason, reasons)
			}
		})
	}
}

// Total latency over the budget without a lock wait over it is a warning
// with the lab noise, never a verdict change; total_latency/v1 proofs get none.
func TestStallWarnings_LockWaitV1(t *testing.T) {
	p := lockProof()
	obsByID(&p, "O-1").Value = num(350)
	p.Observations = append(p.Observations, Observation{ID: "O-5", Type: ObsLabNoise, Subject: "lab", Value: num(41),
		ScheduledAt: "2026-11-28T09:59:00Z", StartedAt: "2026-11-28T09:59:00Z", SHA: sha('8')})
	ws := StallWarnings(p)
	want := Warning{What: "write probe latency 350 ms on public.t is over the 200 ms budget without a heavyweight-lock wait over it (lock wait at most 18 ms); lab noise p99 41 ms",
		Evidence: []string{"O-1", "O-3", "O-5"}}
	if len(ws) != 1 || ws[0].What != want.What || !slices.Equal(ws[0].Evidence, want.Evidence) {
		t.Fatalf("StallWarnings = %+v, want %+v", ws, want)
	}
	if v := ComputeVerdict(p); v != VerdictGreen {
		t.Fatalf("verdict %s, want green", v)
	}
	p.Evaluation = ""
	if ws := StallWarnings(p); len(ws) != 0 {
		t.Fatalf("total_latency/v1 proof got warnings %+v", ws)
	}
}

// The evaluation mode is covered by the digest: absent, total_latency/v1 and
// lock_wait/v1 are three different proofs.
func TestDigest_CoversEvaluation(t *testing.T) {
	seen := map[string]string{}
	for _, mode := range []string{"", EvalTotalLatencyV1, EvalLockWaitV1} {
		p := greenProof()
		p.Evaluation = mode
		d := mustDigest(t, p)
		if prev, ok := seen[d]; ok {
			t.Fatalf("evaluation %q and %q have the same digest", prev, mode)
		}
		seen[d] = mode
	}
}

// The lock_wait/v1 example is schema-valid, agrees with code, and a
// lock_wait/v1 proof whose stall budget has no lock-wait evidence is refused
// by the schema.
func TestLockWaitExample(t *testing.T) {
	p := loadProofExample(t, "proof-lock-wait.json")
	if p.Evaluation != EvalLockWaitV1 {
		t.Fatalf("evaluation %q", p.Evaluation)
	}
	if got, reasons := Evaluate(p); got != p.Verdict {
		t.Fatalf("Evaluate = %s, stored %s (%q)", got, p.Verdict, reasons)
	}
	if d := mustDigest(t, p); d != p.ProofDigest {
		t.Fatalf("stored proof_digest %s, computed %s", p.ProofDigest, d)
	}
	if len(StallWarnings(p)) != len(p.Warnings) {
		t.Fatalf("stored warnings %+v, StallWarnings %+v", p.Warnings, StallWarnings(p))
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate("proof.v1.json", b); err != nil {
		t.Fatalf("Go round-trip is not schema-valid: %v", err)
	}
	q := lockProof()
	q.Observations = slices.DeleteFunc(q.Observations, func(o Observation) bool { return o.ID == "O-3" })
	q.Invariants[0].Evidence = []string{"O-1"}
	b, _ = json.Marshal(q)
	if err := schema.Validate("proof.v1.json", b); err == nil {
		t.Fatal("lock_wait/v1 proof with a stall budget and no probe_lock_wait_ms was accepted")
	}
	q.Evaluation = ""
	b, _ = json.Marshal(q)
	if err := schema.Validate("proof.v1.json", b); err != nil {
		t.Fatalf("the same proof under total_latency/v1 must stay valid: %v", err)
	}
}
