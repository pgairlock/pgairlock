package main

import "testing"

// A lower bound (statement_timeout hit) is censored: its true value can be
// anything at or above it, so every aggregate it can influence is a lower bound.
func TestMedMaxLBCensoredBelowMedianAndMax(t *testing.T) {
	cases := []struct {
		name     string
		in       []value
		med, max value
	}{
		{"censored below median and max", []value{{10, true}, {50, false}, {60, false}}, value{50, true}, value{60, true}},
		{"censored at the max", []value{{10, false}, {20, false}, {100, true}}, value{20, false}, value{100, true}},
		{"censored below, even count", []value{{5, true}, {40, false}, {50, false}, {70, false}}, value{45, true}, value{70, true}},
		{"no censoring", []value{{1, false}, {2, false}, {3, false}}, value{2, false}, value{3, false}},
	}
	for _, c := range cases {
		m, x := medMaxLB(c.in)
		if m != c.med || x != c.max {
			t.Errorf("%s: got %v / %v, want %v / %v", c.name, m, x, c.med, c.max)
		}
	}
}

func TestProbeCellCensoredBelowIsLowerBound(t *testing.T) {
	got := probeCell([]value{{10, true}, {50, false}, {60, false}}, 3)
	if want := "≥ 50 / ≥ 60"; got != want {
		t.Fatalf("cell = %q, want %q", got, want)
	}
}
