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

func fullProbes(ms float64) []ProbeResult {
	var out []ProbeResult
	for _, p := range expectedProbes() {
		out = append(out, ProbeResult{Probe: p, Samples: 100, MaxStallMs: ms})
	}
	return out
}

func row(t *testing.T, md, scenario string) string {
	t.Helper()
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(l, "| "+scenario+" ") {
			return l
		}
	}
	t.Fatalf("no row for %s in\n%s", scenario, md)
	return ""
}

func cells(r string) []string {
	parts := strings.Split(strings.Trim(r, "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// Columns: 0 scenario, 1 runs, 2 complete, 3 DDL result, 4 DDL ms, 5 read CI, 6 write CI, 7 read C, 8 write C, ...
func TestMarkdownMissingProbeIsNA(t *testing.T) {
	rr := RunResult{Scenario: "S1", Run: 1, Steps: []Step{{SQL: "CREATE INDEX", DurationMs: 10}},
		Probes: []ProbeResult{{Probe: "write:customer_interactions", Samples: 100, MaxStallMs: 900}}}
	validate(&rr, nil, expectedProbes(), 10)
	c := cells(row(t, markdown(Report{Runs: []RunResult{rr}}), "S1"))
	if c[2] != "0/1" {
		t.Errorf("complete = %q, want 0/1", c[2])
	}
	// The only run is incomplete, so no number is aggregated (review round 3).
	for _, i := range []int{5, 6, 7, 8} {
		if c[i] != "n/a" {
			t.Errorf("missing probe column %d = %q, want n/a", i, c[i])
		}
	}
}

func TestMarkdownEmptySeriesIsNA(t *testing.T) {
	probes := fullProbes(3)
	probes[0].Samples, probes[0].MaxStallMs = 0, 0 // read:customer_interactions recorded nothing
	rr := RunResult{Scenario: "S2", Run: 1, Probes: probes}
	validate(&rr, nil, expectedProbes(), 10)
	c := cells(row(t, markdown(Report{Runs: []RunResult{rr}}), "S2"))
	if c[5] != "n/a" {
		t.Errorf("empty series rendered as %q, want n/a (never as a 0 ms stall)", c[5])
	}
	if c[2] != "0/1" {
		t.Errorf("complete = %q, want 0/1", c[2])
	}
}

// A timed-out run is incomplete and excluded from the aggregates; lower-bound
// rendering itself is covered by TestProbeCellCensoredBelowIsLowerBound.
func TestMarkdownTimedOutRunIsExcluded(t *testing.T) {
	ok := RunResult{Scenario: "S3", Run: 1, Probes: fullProbes(4000)}
	to := RunResult{Scenario: "S3", Run: 2, Probes: fullProbes(4000)}
	to.Probes[0].MaxStallMs, to.Probes[0].LowerBound, to.Probes[0].Errors = 60000, true, 1
	validate(&ok, nil, expectedProbes(), 10)
	validate(&to, nil, expectedProbes(), 10)
	c := cells(row(t, markdown(Report{Runs: []RunResult{ok, to}}), "S3"))
	if c[5] != "4000 / 4000 (1/2 runs)" {
		t.Errorf("read CI = %q, want only the complete run", c[5])
	}
	if c[2] != "1/2" {
		t.Errorf("complete = %q, want 1/2", c[2])
	}
}

func TestMarkdownPartialRunsAreMarked(t *testing.T) {
	a := RunResult{Scenario: "S5a", Run: 1, Probes: fullProbes(100)}
	b := RunResult{Scenario: "S5a", Run: 2, Error: "clone_lease_busy"}
	validate(&a, nil, expectedProbes(), 10)
	validate(&b, nil, expectedProbes(), 10)
	c := cells(row(t, markdown(Report{Runs: []RunResult{a, b}}), "S5a"))
	if c[5] != "100 / 100 (1/2 runs)" {
		t.Errorf("partial = %q", c[5])
	}
}

func TestValidate(t *testing.T) {
	good := RunResult{Probes: fullProbes(2)}
	validate(&good, nil, expectedProbes(), 10)
	if !good.Complete || len(good.Issues) != 0 {
		t.Fatalf("complete run flagged: %v", good.Issues)
	}
	few := RunResult{Probes: fullProbes(2)}
	few.Probes[1].Samples = 3
	few.Probes[2].Gaps = 1
	few.Probes = few.Probes[:3] // write:customers missing
	validate(&few, nil, expectedProbes(), 10)
	if few.Complete || len(few.Issues) != 3 {
		t.Fatalf("issues = %v, want 3 (few samples, gap, missing)", few.Issues)
	}
	failed := RunResult{Error: "boom"}
	validate(&failed, nil, expectedProbes(), 10)
	if failed.Complete || len(failed.Issues) != 5 {
		t.Fatalf("issues = %v", failed.Issues)
	}
}

func TestMarkdownCountsFailedDDLAndSkipsPreamble(t *testing.T) {
	rep := Report{Runs: []RunResult{
		{Scenario: "S4", Run: 1, Complete: true, Steps: []Step{{SQL: "SET lock_timeout = '100ms'", DurationMs: 1}, {SQL: "ALTER TABLE x", DurationMs: 100, SQLState: "55P03", Error: "lock timeout"}},
			Probes: []ProbeResult{{Probe: "read:customer_interactions", Samples: 100, MaxStallMs: 98}}},
		{Scenario: "S4", Run: 2, Complete: true, Steps: []Step{{SQL: "SET lock_timeout = '100ms'", DurationMs: 1}, {SQL: "ALTER TABLE x", DurationMs: 102, SQLState: "55P03", Error: "lock timeout"}},
			Probes: []ProbeResult{{Probe: "read:customer_interactions", Samples: 100, MaxStallMs: 101, Gaps: 1, Errors: 2}}},
	}}
	md := markdown(rep)
	for _, want := range []string{"55P03 ×2", "| 101 / 102 |", "| 100 / 101 |", "| 1 | 2 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}
