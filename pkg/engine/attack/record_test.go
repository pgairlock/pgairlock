package attack

import (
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
