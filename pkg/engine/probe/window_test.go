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
		if got := Uncovered(c.samples, start, end, iv); (got != "") != c.hole {
			t.Errorf("%s: Uncovered = %q, want hole=%v", c.name, got, c.hole)
		}
	}
}
