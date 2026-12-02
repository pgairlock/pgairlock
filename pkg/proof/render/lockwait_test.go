package render

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// A lock_wait/v1 proof shows the lock-wait bounds the budget is judged on and
// the total latency next to them; total latency over the budget alone is not
// rendered as broken.
func TestMarkdown_LockWaitV1(t *testing.T) {
	p := loadExample(t, "lock-wait")
	md := Markdown(p)
	for _, want := range []string{
		"_Stall budgets judge the longest heavyweight-lock wait of a probe (lock\\_wait/v1); total latency is shown, not budgeted._",
		"| 200 ms | lock wait 0–9.2 ms (O-3), total 350 ms (O-1) |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "**Broken**") || strings.Contains(md, "**At risk**") {
		t.Errorf("total latency over budget without a lock wait is rendered as a concern:\n%s", md)
	}
}

func TestConcerns_LockWaitV1(t *testing.T) {
	setLock := func(lower, upper string, coverage string) proof.Proof {
		p := loadExample(t, "lock-wait")
		for i, o := range p.Observations {
			if o.Type == proof.ObsProbeLockWait {
				lo, up := proof.Number(lower), proof.Number(upper)
				p.Observations[i].Value, p.Observations[i].LowerBoundMS, p.Observations[i].UpperBoundMS = &lo, &lo, &up
				p.Observations[i].Coverage = coverage
				if coverage == proof.CoverageIncomplete {
					p.Observations[i].CoverageReason = "probe reconnected"
				}
			}
		}
		return p
	}
	cases := []struct {
		name   string
		p      proof.Proof
		status proof.InvariantStatus
		broken bool
		text   string
	}{
		{"broken", setLock("250", "260", proof.CoverageComplete), proof.StatusBroken, true,
			"write lock wait 250–260 ms vs budget 200 ms (O-3); total 350 ms (O-1)"},
		{"straddling", setLock("150", "230", proof.CoverageComplete), proof.StatusUnobserved, false,
			"write lock wait 150–230 ms vs budget 200 ms (O-3); total 350 ms (O-1)"},
		{"incomplete", setLock("1", "350", proof.CoverageIncomplete), proof.StatusUnobserved, false,
			"write lock wait 1–350 ms vs budget 200 ms, coverage incomplete: probe reconnected (O-3); total 350 ms (O-1)"},
	}
	// Review of #287: a sampler error after a proven break keeps the break.
	errAfterBreak := setLock("250", "260", proof.CoverageComplete)
	for i, o := range errAfterBreak.Observations {
		if o.Type == proof.ObsProbeLockWait {
			errAfterBreak.Observations[i].Error = "sampler connection lost"
		}
	}
	cases = append(cases, struct {
		name   string
		p      proof.Proof
		status proof.InvariantStatus
		broken bool
		text   string
	}{"sampler error after a proven break", errAfterBreak, proof.StatusHeld, true,
		"write lock wait 250–260 ms vs budget 200 ms, lock sampler error: sampler connection lost (O-3); total 350 ms (O-1)"})
	// 2026-12-02: incomplete coverage within the budget by total latency is
	// held and not at risk.
	held := setLock("1", "40", proof.CoverageIncomplete)
	held.Invariants[0].Status = proof.StatusHeld
	if cs := Concerns(held); len(cs) != 0 {
		t.Errorf("incomplete coverage within budget: Concerns = %+v, want none", cs)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.p.Invariants[0].Status = c.status
			cs := Concerns(c.p)
			if len(cs) != 1 || cs[0].Text != c.text || cs[0].Broken != c.broken {
				t.Fatalf("Concerns = %+v, want one %q (broken %v)", cs, c.text, c.broken)
			}
		})
	}
}
