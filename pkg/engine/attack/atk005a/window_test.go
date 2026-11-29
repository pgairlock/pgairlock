package atk005a

import (
	"strconv"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Round-4 #65/#81: ATK-005a's read series must cover the whole attack window
// (reader hold until the DDL returned); a truncated prefix or suffix is a gap,
// so the attack is inconclusive, never held.
func TestRecordWindow_TruncatedSeriesIsInconclusive(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	at := func(from, to int) probe.Series {
		s := probe.Series{Target: probe.Target{Kind: probe.Read, Table: "public.t"}}
		for m := from; m <= to; m += 10 {
			x := t0.Add(time.Duration(m) * time.Millisecond)
			s.Samples = append(s.Samples, probe.Sample{ScheduledAt: x, StartedAt: x, Duration: time.Millisecond})
		}
		return s
	}
	n := 0
	add := func(proof.Observation) string { n++; return "O-" + strconv.Itoa(n) }
	start, end := t0.Add(100*time.Millisecond), t0.Add(400*time.Millisecond)
	decide := func(s probe.Series) proof.AttackStatus {
		ids := recordWindow(add, []probe.Series{s}, probe.DefaultInterval, 200, start, end)
		st, _ := Decide(Outcome{MigrationWaited: true, ProbeQueued: true, MaxReadStallMS: ids.Max, ProbeLowerBound: ids.Lower,
			ProbeErrors: ids.Errors, ProbeGaps: ids.Gaps, BudgetMS: 200, DDLCompleted: false, SQLState: "55P03"})
		return st
	}
	if got := decide(at(0, 500)); got != proof.AttackHeld {
		t.Fatalf("full coverage: %s, want held", got)
	}
	for name, s := range map[string]probe.Series{
		"truncated prefix": at(200, 500),
		"truncated suffix": at(0, 300),
		"empty":            {Target: probe.Target{Kind: probe.Read, Table: "public.t"}},
	} {
		if got := decide(s); got != proof.AttackInconclusive {
			t.Errorf("%s: %s, want inconclusive", name, got)
		}
	}
}
