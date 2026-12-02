package atk005a

import (
	"strconv"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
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
			s.Samples = append(s.Samples, probe.Sample{ScheduledAt: x, StartedAt: x, Duration: time.Millisecond,
				ExecStart: x, ExecEnd: x.Add(time.Millisecond), Backend: backend})
		}
		return s
	}
	n := 0
	add := func(proof.Observation) string { n++; return "O-" + strconv.Itoa(n) }
	start, end := t0.Add(100*time.Millisecond), t0.Add(400*time.Millisecond)
	decide := func(s probe.Series) proof.AttackStatus {
		ids := recordWindow(add, []probe.Series{s}, probe.DefaultInterval, 200, start, end, quietPolls(t0, 600))
		st, _ := Decide(outcomeOf(ids, 200, true, true, attack.Migration{SQLState: "55P03"}))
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

var backend = probe.Backend{PID: 101, Gen: 1}

// quietPolls: a lock sampler polling every 5 ms over [0, toMS] ms that sees
// the probe backend idle (no lock wait).
func quietPolls(t0 time.Time, toMS int) attack.LockPolls {
	lp := attack.LockPolls{Interval: probe.DefaultLockPollInterval}
	for m := 0; m <= toMS; m += 5 {
		x := t0.Add(time.Duration(m) * time.Millisecond)
		lp.Polls = append(lp.Polls, probe.Poll{ClientBefore: x, ClientAfter: x, TBefore: x, TAfter: x.Add(500 * time.Microsecond),
			Watched: []probe.Backend{backend}, Activity: []probe.Activity{{PID: backend.PID, State: "idle"}}})
	}
	return lp
}

// Under lock_wait/v1 ATK-005a judges the read series' lock wait, not its
// total latency: a slow read without a lock wait holds, a proven lock wait
// over the budget breaks, and a sampler failure is inconclusive.
func TestOutcome_JudgesLockWait(t *testing.T) {
	m := attack.Migration{SQLState: "55P03"}
	for _, c := range []struct {
		name string
		ids  attack.ProbeIDs
		want proof.AttackStatus
	}{
		{"350 ms total latency, lock wait held", attack.ProbeIDs{Max: 350, Lock: probe.LockHeld, LockLowerMS: 3}, proof.AttackHeld},
		{"lock wait over budget", attack.ProbeIDs{Max: 260, Lock: probe.LockBroken, LockLowerMS: 250}, proof.AttackBroke},
		{"lock wait unobserved", attack.ProbeIDs{Max: 20, Lock: probe.LockUnobserved}, proof.AttackInconclusive},
	} {
		if got, why := Decide(outcomeOf(c.ids, 200, true, true, m)); got != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got, why, c.want)
		}
	}
}
