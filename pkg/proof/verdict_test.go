package proof

import "testing"

func TestComputeVerdict(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"baseline green", func(p *Proof) {}, VerdictGreen},

		// red
		{"required invariant broken", func(p *Proof) {
			p.Invariants[0].Status = StatusBroken
		}, VerdictRed},
		{"migration did not complete", func(p *Proof) {
			p.Trials[0].MigrationCompleted = false
			p.Trials[0].MigrationError = "canceling statement due to lock timeout"
		}, VerdictRed},
		{"status says held but observation exceeds budget", func(p *Proof) {
			p.Observations[0].Value = num(1580)
		}, VerdictRed},
		{"lower bound already over budget counts as observed and broken", func(p *Proof) {
			p.Observations[0].Value = num(900)
			p.Observations[0].LowerBound = true
		}, VerdictRed},
		{"attack broke a required invariant", func(p *Proof) {
			p.Attacks[0].Status = AttackBroke
			p.Attacks[0].Invariant = "write_stall_budget.public.t"
		}, VerdictRed},
		{"attack broke an invariant not declared in the proof", func(p *Proof) {
			p.Attacks[0].Status = AttackBroke
		}, VerdictRed},
		{"red beats amber", func(p *Proof) {
			p.Invariants[0].Status = StatusBroken
			p.Attacks[0].Status = AttackInconclusive
		}, VerdictRed},

		// amber
		{"lower bound under budget is incomplete", func(p *Proof) {
			p.Observations[0].Value = num(150)
			p.Observations[0].LowerBound = true
		}, VerdictAmber},
		{"lower bound exactly at budget is incomplete", func(p *Proof) {
			p.Observations[0].Value = num(200)
			p.Observations[0].LowerBound = true
		}, VerdictAmber},
		{"required invariant unobserved", func(p *Proof) {
			p.Invariants[0].Status = StatusUnobserved
		}, VerdictAmber},
		{"required invariant without evidence", func(p *Proof) {
			p.Invariants[0].Evidence = nil
		}, VerdictAmber},
		{"evidence cites unknown observation", func(p *Proof) {
			p.Invariants[0].Evidence = []string{"O-99"}
		}, VerdictAmber},
		{"probe error on evidence is never a short stall", func(p *Proof) {
			p.Observations[0].Value = nil
			p.Observations[0].Error = "connection reset by peer"
		}, VerdictAmber},
		{"observation error anywhere", func(p *Proof) {
			p.Observations[1].Error = "sampler gap 1200ms"
		}, VerdictAmber},
		{"attack inconclusive", func(p *Proof) {
			p.Attacks[0].Status = AttackInconclusive
		}, VerdictAmber},
		{"required attack never ran", func(p *Proof) {
			p.Attacks = nil
		}, VerdictAmber},
		{"no trials", func(p *Proof) {
			p.Trials = nil
		}, VerdictAmber},
		{"no required invariants", func(p *Proof) {
			p.Invariants[0].Required = false
		}, VerdictAmber},
		// A statement the planner does not understand requires
		// statement_understood. No evidence can satisfy it, so the proof is
		// amber, never green, whether the invariant is undeclared or declared
		// as held with evidence.
		{"not-understood statement, invariant undeclared", func(p *Proof) {
			p.Change.Statements[0].Operation = "unknown"
			p.Change.Statements[0].Requires = append(p.Change.Statements[0].Requires, "statement_understood")
		}, VerdictAmber},
		{"not-understood statement, invariant declared held", func(p *Proof) {
			p.Change.Statements[0].Operation = "unknown"
			p.Change.Statements[0].Requires = append(p.Change.Statements[0].Requires, "statement_understood")
			p.Invariants = append(p.Invariants, Invariant{ID: "statement_understood.public.t", Required: true,
				Status: StatusHeld, Evidence: []string{"O-2"}})
		}, VerdictAmber},

		// optional invariants do not decide the color
		{"optional invariant broken stays green", func(p *Proof) {
			p.Invariants = append(p.Invariants, Invariant{ID: "read_stall_budget.public.t", Required: false,
				BudgetMS: i64(10), Status: StatusBroken, Evidence: []string{"O-1"}})
		}, VerdictGreen},
		{"non-duration observation is not compared to budget", func(p *Proof) {
			p.Observations = append(p.Observations, obsAt("O-3", "blocked_writers", "public.t", 100000))
			p.Invariants[0].Evidence = []string{"O-1", "O-3"}
		}, VerdictGreen},
		{"stored verdict is ignored", func(p *Proof) {
			p.Verdict = VerdictRed
		}, VerdictGreen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := greenProof()
			tt.mutate(&p)
			if got := ComputeVerdict(p); got != tt.want {
				_, reasons := Evaluate(p)
				t.Fatalf("ComputeVerdict = %s, want %s (reasons: %v)", got, tt.want, reasons)
			}
		})
	}
}

// not_checked and warnings are informational: for every base case, empty and
// non-empty lists must give the same color.
func TestComputeVerdictIgnoresNotCheckedAndWarnings(t *testing.T) {
	bases := map[string]func(p *Proof){
		"green": func(p *Proof) {},
		"amber": func(p *Proof) { p.Attacks[0].Status = AttackInconclusive },
		"red":   func(p *Proof) { p.Invariants[0].Status = StatusBroken },
	}
	for name, base := range bases {
		t.Run(name, func(t *testing.T) {
			empty := greenProof()
			base(&empty)
			full := greenProof()
			base(&full)
			full.NotChecked = []NotChecked{{What: "comments, domains, non-table grants", Why: "outside comparison model"}}
			full.Warnings = []Warning{{What: "column order differs after rollback", Evidence: []string{"O-2"}}}
			nilLists := greenProof()
			base(&nilLists)
			nilLists.NotChecked, nilLists.Warnings = nil, nil

			a, b, c := ComputeVerdict(empty), ComputeVerdict(full), ComputeVerdict(nilLists)
			if a != b || a != c || string(a) != name {
				t.Fatalf("empty=%s full=%s nil=%s, want all %s", a, b, c, name)
			}
		})
	}
}

func TestEvaluateExplainsVerdict(t *testing.T) {
	p := greenProof()
	p.Invariants[0].Status = StatusBroken
	v, reasons := Evaluate(p)
	if v != VerdictRed || len(reasons) == 0 {
		t.Fatalf("Evaluate = %s %v, want red with reasons", v, reasons)
	}
	if _, r := Evaluate(greenProof()); len(r) != 0 {
		t.Fatalf("green proof has reasons: %v", r)
	}
}
