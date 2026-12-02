package rehearse

import (
	"slices"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// recordLabNoise records lab_noise_ms: the nearest-rank p99 probe latency of
// the samples of every series scheduled in the warm-up window [from, to),
// before the migration starts. It describes the machine, not the migration;
// without a successful warm-up sample it is an errored observation.
func recordLabNoise(add func(proof.Observation) string, series []probe.Series, from, to time.Time) string {
	var d []time.Duration
	for _, s := range series {
		for _, smp := range s.Samples {
			if smp.Err == nil && !smp.ScheduledAt.Before(from) && smp.ScheduledAt.Before(to) {
				d = append(d, smp.Duration)
			}
		}
	}
	o := proof.Observation{Type: proof.ObsLabNoise, Subject: "lab", ScheduledAt: attack.Ts(from), StartedAt: attack.Ts(from), SHA: attack.SHA([]any{d, from, to})}
	if len(d) == 0 {
		o.Error = "no successful probe sample in the warm-up window"
		return add(o)
	}
	slices.Sort(d)
	rank := (99*len(d) + 99) / 100 // ceil(0.99 n)
	o.Value = attack.Num(float64(d[rank-1].Microseconds()) / 1000)
	return add(o)
}
