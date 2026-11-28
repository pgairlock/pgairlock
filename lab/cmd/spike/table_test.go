package main

import (
	"strings"
	"testing"
)

func TestMedMax(t *testing.T) {
	cases := []struct {
		in       []float64
		med, max float64
	}{
		{nil, 0, 0},
		{[]float64{5}, 5, 5},
		{[]float64{3, 1, 2}, 2, 3},
		{[]float64{4, 1, 3, 2}, 2.5, 4},
	}
	for _, c := range cases {
		m, x := medMax(c.in)
		if m != c.med || x != c.max {
			t.Errorf("medMax(%v) = %v,%v want %v,%v", c.in, m, x, c.med, c.max)
		}
	}
}

func TestMarkdownCountsFailedDDLAndSkipsPreamble(t *testing.T) {
	rep := Report{Runs: []RunResult{
		{Scenario: "S4", Run: 1, Steps: []Step{{SQL: "SET lock_timeout = '100ms'", DurationMs: 1}, {SQL: "ALTER TABLE x", DurationMs: 100, SQLState: "55P03", Error: "lock timeout"}},
			Probes: []ProbeResult{{Probe: "read:customer_interactions", MaxStallMs: 98}}},
		{Scenario: "S4", Run: 2, Steps: []Step{{SQL: "SET lock_timeout = '100ms'", DurationMs: 1}, {SQL: "ALTER TABLE x", DurationMs: 102, SQLState: "55P03", Error: "lock timeout"}},
			Probes: []ProbeResult{{Probe: "read:customer_interactions", MaxStallMs: 101, Gaps: 1, Errors: 2}}},
	}}
	md := markdown(rep)
	for _, want := range []string{"55P03 ×2", "| 101 / 102 |", "| 100 / 101 |", "| 1 | 2 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}
