package rehearse

import (
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// PR 3 of #98: under lock_wait/v1 the stall invariants' status comes from the
// lock-wait judgement of the cited series, never from total latency, and the
// evidence cites the lock wait next to the total.
func TestInvariants_StallStatusFromLockWait(t *testing.T) {
	o := Options{}
	o.defaults()
	pl := plan.BuildWith(parse.ParseFile("V2__idx.sql", "CREATE INDEX ON t (x);\n"), plan.Options{PublicSearchPath: true})
	for _, c := range []struct {
		name string
		ids  attack.ProbeIDs
		want proof.InvariantStatus
	}{
		{"350 ms total, lock wait held", attack.ProbeIDs{Stall: "O-1", LockWait: "O-2", Max: 350, Lock: probe.LockHeld}, proof.StatusHeld},
		{"50 ms total, lock wait broken", attack.ProbeIDs{Stall: "O-1", LockWait: "O-2", Max: 50, Lock: probe.LockBroken}, proof.StatusBroken},
		{"lock wait unobserved", attack.ProbeIDs{Stall: "O-1", LockWait: "O-2", Max: 10, Lock: probe.LockUnobserved}, proof.StatusUnobserved},
		{"held lock wait with a probe gap", attack.ProbeIDs{Stall: "O-1", LockWait: "O-2", Extra: []string{"O-3"}, Gaps: 1, Lock: probe.LockHeld}, proof.StatusUnobserved},
	} {
		r := &run{o: o, plan: pl, perfProbes: map[string]attack.ProbeIDs{"write:public.t": c.ids}, b: &book{}}
		var got proof.Invariant
		for _, inv := range r.invariants(nil) {
			if inv.ID == "write_stall_budget.public.t" {
				got = inv
			}
		}
		if got.Status != c.want {
			t.Errorf("%s: %s, want %s", c.name, got.Status, c.want)
		}
		if len(got.Evidence) < 2 || got.Evidence[0] != "O-1" || got.Evidence[1] != "O-2" {
			t.Errorf("%s: evidence %v, want the stall and its lock wait", c.name, got.Evidence)
		}
	}
}

// lab_noise_ms is the p99 probe latency of the warm-up window, over every
// series, without the samples of the migration window.
func TestLabNoise_P99OfWarmup(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var smp []probe.Sample
	for i := range 100 {
		s := t0.Add(time.Duration(i) * 10 * time.Millisecond)
		d := time.Millisecond
		if i == 98 {
			d = 40 * time.Millisecond // the p99 of 100 samples is the 99th smallest
		}
		if i == 99 {
			d = 90 * time.Millisecond
		}
		smp = append(smp, probe.Sample{ScheduledAt: s, StartedAt: s, Duration: d})
	}
	mig := t0.Add(time.Second)
	smp = append(smp, probe.Sample{ScheduledAt: mig, StartedAt: mig, Duration: 5 * time.Second}) // in the migration
	b := &book{}
	id := recordLabNoise(b.add, []probe.Series{{Samples: smp[:50]}, {Samples: smp[50:]}}, t0, mig)
	o := b.obs[0]
	if o.ID != id || o.Type != proof.ObsLabNoise || o.Error != "" || o.Value == nil || *o.Value != "40" {
		t.Fatalf("%+v", o)
	}
	id = recordLabNoise(b.add, nil, t0, mig)
	if o := b.obs[1]; o.ID != id || o.Error == "" || o.Value != nil {
		t.Fatalf("no warm-up samples: %+v", o)
	}
}
