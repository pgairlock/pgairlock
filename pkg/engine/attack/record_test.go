package attack

import (
	"errors"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func recorder() (func(proof.Observation) string, *[]proof.Observation) {
	var obs []proof.Observation
	return func(o proof.Observation) string {
		o.ID = "O-" + string(rune('A'+len(obs)))
		obs = append(obs, o)
		return o.ID
	}, &obs
}

// Review #65: an empty probe series covers nothing; it can never support held.
func TestRecordProbe_EmptySeriesIsAGap(t *testing.T) {
	add, _ := recorder()
	ids := RecordProbe(add, probe.Series{Target: probe.Target{Kind: probe.Write, Table: "public.t"}}, 10*time.Millisecond)
	if ids.Gaps == 0 && ids.Errors == 0 {
		t.Fatalf("empty series: %+v would let the invariant be held", ids)
	}
}

// Review #65: a series that stops before the migration window ends is a gap,
// recorded as an errored probe_gap observation.
func TestRecordProbeIn_WindowHoleIsAGap(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	var smp []probe.Sample
	for m := 0; m <= 50; m += 10 {
		s := t0.Add(time.Duration(m) * time.Millisecond)
		smp = append(smp, probe.Sample{ScheduledAt: s, StartedAt: s, Duration: time.Millisecond})
	}
	add, obs := recorder()
	s := probe.Series{Target: probe.Target{Kind: probe.Write, Table: "public.t"}, Samples: smp}
	ids := RecordProbeIn(add, s, 10*time.Millisecond, 20*time.Millisecond, t0.Add(20*time.Millisecond), t0.Add(200*time.Millisecond))
	if ids.Gaps == 0 {
		t.Fatalf("truncated suffix: %+v", ids)
	}
	gapped := false
	for _, o := range *obs {
		if o.Type == "probe_gap" && o.Error != "" {
			gapped = true
		}
	}
	if !gapped {
		t.Fatalf("no errored probe_gap observation: %+v", *obs)
	}
	full := RecordProbeIn(add, s, 10*time.Millisecond, 20*time.Millisecond, t0.Add(10*time.Millisecond), t0.Add(40*time.Millisecond))
	if full.Gaps != 0 {
		t.Fatalf("covered window: %+v", full)
	}
}

// Flaky containment (#200): a client-side scheduling hiccup during the
// warm-up or settle window, outside the migration window, cannot hide a stall
// the migration caused (it holds no lock then), so it must not make the series
// incomplete or set its max stall. The same hiccup inside the window still
// counts, and so does a probe error anywhere in the series.
func TestRecordProbeIn_JudgesOnlyTheWindow(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	iv := 10 * time.Millisecond
	// A 10 ms series over [0, 400] ms whose sample at slot slow started late by
	// late (a stalled client), and whose sample at slot bad errored.
	series := func(slow int, late time.Duration, bad int) probe.Series {
		var smp []probe.Sample
		for m := 0; m <= 400; m += 10 {
			s := t0.Add(time.Duration(m) * time.Millisecond)
			x := probe.Sample{ScheduledAt: s, StartedAt: s, Duration: time.Millisecond}
			if m == slow {
				x.StartedAt = s.Add(late)
			}
			if m == bad {
				x.Err = errors.New("probe failed")
			}
			smp = append(smp, x)
		}
		return probe.Series{Target: probe.Target{Kind: probe.Read, Table: "public.t"}, Samples: smp}
	}
	start, end := t0.Add(200*time.Millisecond), t0.Add(230*time.Millisecond) // the migration
	for _, c := range []struct {
		name         string
		s            probe.Series
		gaps, errors int
		maxOver      float64 // the recorded max stall must exceed this (ms)
		maxUnder     float64 // ... and stay at or below this (ms)
	}{
		{"hiccup in warm-up", series(50, 100*time.Millisecond, -1), 0, 0, 0, 10},
		{"warm-up hiccup spanning the window", series(50, 300*time.Millisecond, -1), 1, 0, 300, 310},
		{"hiccup in settle", series(300, 300*time.Millisecond, -1), 0, 0, 0, 10},
		{"hiccup in the window", series(210, 50*time.Millisecond, -1), 1, 0, 50, 60},
		{"late sample reaching into the window", series(190, 50*time.Millisecond, -1), 1, 0, 50, 60},
		{"error in settle", series(-1, 0, 300), 0, 1, 0, 10},
	} {
		add, _ := recorder()
		ids := RecordProbeIn(add, c.s, iv, 2*iv, start, end)
		if ids.Gaps != c.gaps || ids.Errors != c.errors || ids.Max <= c.maxOver || ids.Max > c.maxUnder {
			t.Errorf("%s: %+v, want %d gaps, %d errors, max in (%v, %v] ms", c.name, ids, c.gaps, c.errors, c.maxOver, c.maxUnder)
		}
	}
	// A migration shorter than the interval can fall between two samples; the
	// neighbours within the coverage tolerance cover it, as Uncovered allows.
	add, _ := recorder()
	short := RecordProbeIn(add, series(-1, 0, -1), iv, 2*iv, t0.Add(203*time.Millisecond), t0.Add(206*time.Millisecond))
	if short.Gaps != 0 || short.Max <= 0 {
		t.Errorf("3 ms window between two samples: %+v, want covered", short)
	}
}
