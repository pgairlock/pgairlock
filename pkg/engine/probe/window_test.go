package probe

import (
	"testing"
	"time"
)

// Review #65: a stall series must cover the whole migration window, not only
// be free of late samples between the ones it has.
func TestUncovered(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	iv := 10 * time.Millisecond
	at := func(ms ...int) []Sample {
		var out []Sample
		for _, m := range ms {
			s := t0.Add(time.Duration(m) * time.Millisecond)
			out = append(out, Sample{ScheduledAt: s, StartedAt: s, Duration: time.Millisecond})
		}
		return out
	}
	start, end := t0.Add(20*time.Millisecond), t0.Add(100*time.Millisecond)
	every := func(from, to int) []int {
		var out []int
		for m := from; m <= to; m += 10 {
			out = append(out, m)
		}
		return out
	}
	cases := []struct {
		name    string
		samples []Sample
		hole    bool
	}{
		{"complete", at(every(0, 110)...), false},
		{"empty", nil, true},
		{"truncated prefix", at(every(60, 110)...), true},
		{"truncated suffix", at(every(0, 50)...), true},
		{"interior gap", at(append(every(0, 40), every(80, 110)...)...), true},
	}
	for _, c := range cases {
		if got := Uncovered(c.samples, start, end, 2*iv); (got != "") != c.hole {
			t.Errorf("%s: Uncovered = %q, want hole=%v", c.name, got, c.hole)
		}
	}
}

// Triage #65: the coverage tolerance is explicit: min(2 x interval, budget/10).
func TestCoverageTolerance(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct{ interval, budget, want time.Duration }{
		{10 * ms, 200 * ms, 20 * ms}, // two intervals
		{10 * ms, 100 * ms, 10 * ms}, // a tenth of the budget
		{50 * ms, 200 * ms, 20 * ms}, // a slow schedule is bounded by the budget
		{10 * ms, 0, 0},              // no budget: no tolerance
	} {
		if got := CoverageTolerance(c.interval, c.budget); got != c.want {
			t.Errorf("CoverageTolerance(%v, %v) = %v, want %v", c.interval, c.budget, got, c.want)
		}
	}
	// A 15 ms hole passes a 20 ms tolerance and fails a 10 ms one.
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	var smp []Sample
	for _, m := range []int{0, 10, 20, 35, 45, 55} {
		s := t0.Add(time.Duration(m) * ms)
		smp = append(smp, Sample{ScheduledAt: s, StartedAt: s, Duration: 0})
	}
	if h := Uncovered(smp, t0, t0.Add(55*ms), CoverageTolerance(10*ms, 200*ms)); h != "" {
		t.Errorf("15 ms hole within a 20 ms tolerance: %q", h)
	}
	if h := Uncovered(smp, t0, t0.Add(55*ms), CoverageTolerance(10*ms, 100*ms)); h == "" {
		t.Error("15 ms hole passed a 10 ms tolerance")
	}
}
