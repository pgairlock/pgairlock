package main

import (
	"strings"
	"testing"
)

func TestOptionsSelect(t *testing.T) {
	bad := []struct {
		o    options
		want string
	}{
		{options{runs: 0}, "runs"},
		{options{runs: -1}, "runs"},
		{options{runs: 1, only: []string{"S1", "S9"}}, "S9"},
		{options{runs: 1, only: []string{""}}, "unknown scenario"},
		{options{runs: 1, only: []string{}}, "no scenario"},
	}
	for _, c := range bad {
		if _, err := c.o.selected(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want mention of %q", c.o, err, c.want)
		}
	}
	all, err := options{runs: 1}.selected()
	if err != nil || len(all) != len(scenarios) {
		t.Fatalf("default selection: %d scenarios, err %v", len(all), err)
	}
	two, err := options{runs: 3, only: []string{"S4", "S1"}}.selected()
	if err != nil || len(two) != 2 || two[0].ID != "S1" || two[1].ID != "S4" {
		t.Fatalf("selection = %v, err %v (catalog order expected)", two, err)
	}
}

// Review round 3: numbers aggregate complete runs only; a scenario with no
// complete run shows n/a everywhere.
func TestMarkdownAggregatesCompleteRunsOnly(t *testing.T) {
	good := RunResult{Scenario: "S1", Run: 1, CloneMs: 100, WallMs: 1000, Steps: []Step{{SQL: "CREATE INDEX", DurationMs: 400}}, Probes: fullProbes(400)}
	bad := RunResult{Scenario: "S1", Run: 2, CloneMs: 9000, WallMs: 90000, Steps: []Step{{SQL: "CREATE INDEX", DurationMs: 9000}}, Probes: fullProbes(9000)}
	bad.Probes[0].Gaps = 3 // incomplete
	validate(&good, nil, expectedProbes(), 10)
	validate(&bad, nil, expectedProbes(), 10)
	c := cells(row(t, markdown(Report{Runs: []RunResult{good, bad}}), "S1"))
	// 4 DDL ms, 5-8 probes, 9 clone, 10 wall
	for _, i := range []int{4, 9, 10} {
		if strings.Contains(c[i], "9000") || strings.Contains(c[i], "90000") {
			t.Errorf("column %d = %q includes the incomplete run", i, c[i])
		}
	}
	if c[5] != "400 / 400 (1/2 runs)" {
		t.Errorf("probe cell = %q", c[5])
	}

	none := bad
	none.Scenario = "S2"
	c = cells(row(t, markdown(Report{Runs: []RunResult{none}}), "S2"))
	for _, i := range []int{4, 5, 6, 7, 8, 9, 10} {
		if c[i] != "n/a" {
			t.Errorf("no complete run: column %d = %q, want n/a", i, c[i])
		}
	}
}
