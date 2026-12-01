package atk005a

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestDecide(t *testing.T) {
	ok := Outcome{MigrationWaited: true, ProbeQueued: true, MaxReadStallMS: 40, BudgetMS: 200, DDLCompleted: false, SQLState: "55P03"}
	cases := []struct {
		name string
		mod  func(o *Outcome)
		want proof.AttackStatus
	}{
		{"held: 55P03 within budget, full coverage", func(o *Outcome) {}, proof.AttackHeld},
		{"held: committed within budget", func(o *Outcome) { o.DDLCompleted, o.SQLState = true, "" }, proof.AttackHeld},
		{"broke: read stall over budget", func(o *Outcome) { o.MaxReadStallMS = 1500 }, proof.AttackBroke},
		{"broke: stall over budget even without materialization", func(o *Outcome) { o.MaxReadStallMS = 900; o.ProbeQueued = false }, proof.AttackBroke},
		{"broke: other SQLSTATE after materialization", func(o *Outcome) { o.SQLState = "42501" }, proof.AttackBroke},
		{"broke: statement timeout after materialization", func(o *Outcome) { o.SQLState = "57014" }, proof.AttackBroke},
		{"inconclusive: not materialized", func(o *Outcome) { o.MigrationWaited = false }, proof.AttackInconclusive},
		{"inconclusive: other SQLSTATE without materialization", func(o *Outcome) { o.ProbeQueued = false; o.SQLState = "42501" }, proof.AttackInconclusive},
		{"inconclusive: probe gap", func(o *Outcome) { o.ProbeGaps = 1 }, proof.AttackInconclusive},
		{"inconclusive: probe error", func(o *Outcome) { o.ProbeErrors = 1 }, proof.AttackInconclusive},
		{"inconclusive: timed-out probe within budget is not coverage", func(o *Outcome) { o.ProbeLowerBound = true }, proof.AttackInconclusive},
	}
	for _, c := range cases {
		o := ok
		c.mod(&o)
		got, why := Decide(o)
		if got != c.want || why == "" {
			t.Errorf("%s: got %q (%s), want %q", c.name, got, why, c.want)
		}
	}
}

func TestDecideStopped(t *testing.T) {
	if got, why := Decide(Outcome{Stopped: "no clone: boom"}); got != proof.AttackInconclusive || why != "no clone: boom" {
		t.Errorf("stopped run: got %q %q, want inconclusive with the stop reason", got, why)
	}
}
