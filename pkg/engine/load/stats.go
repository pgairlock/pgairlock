package load

import (
	"slices"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/workload"
)

// Phase is the part of the replay a query was scheduled in.
type Phase string

const (
	// Baseline is before the mark (the migration start).
	Baseline Phase = "baseline"
	// Migration is from the mark to the end of the replay.
	Migration Phase = "migration"
)

// Sample is one scheduled slot of the replay.
type Sample struct {
	Query       int       // index into the mix
	ScheduledAt time.Time // when the open-loop schedule made it due
	// Latency is finished − scheduled: it includes the wait for a free
	// worker, so a stalled replay cannot hide its queued slots.
	Latency time.Duration
	// Code is "" on success, the SQLSTATE of a server error, or
	// CodeClient / CodeCanceled for an error without one.
	Code string
	// Dropped is a slot shed because every worker was busy and the queue
	// was full; it was never executed.
	Dropped bool
}

// Error codes without a server SQLSTATE.
const (
	CodeClient   = "client"   // connection or protocol error on the client
	CodeCanceled = "canceled" // the replay's context ended before the query did
)

// Result is a finished replay.
type Result struct {
	QPS, Concurrency int       // effective (declared, capped by Options)
	Start, Mark, End time.Time // Mark is zero when Mark was never called
	Samples          []Sample  // at most Options.MaxSamples, in completion order
	Unrecorded       int       // slots past MaxSamples: counted, not stored
}

// Stats is one query in one phase.
type Stats struct {
	Query string
	Phase Phase
	// Scheduled = Finished + Dropped. Succeeded ≤ Finished.
	Scheduled, Finished, Succeeded, Dropped int
	Errors                                  map[string]int // by code
	// Nearest-rank percentiles of Latency over Finished queries (zero when
	// none finished). A timed-out query counts with its time to the error.
	P50, P95, P99 time.Duration
}

// Stats summarizes the samples per query and phase: every query of mix in
// the baseline, then every query in the migration window.
func (r Result) Stats(mix []workload.Query) []Stats {
	out := make([]Stats, 0, 2*len(mix))
	lat := make([][]time.Duration, 2*len(mix))
	for _, ph := range []Phase{Baseline, Migration} {
		for _, q := range mix {
			out = append(out, Stats{Query: q.Name, Phase: ph, Errors: map[string]int{}})
		}
	}
	for _, s := range r.Samples {
		if s.Query < 0 || s.Query >= len(mix) {
			continue
		}
		i := s.Query
		if !r.Mark.IsZero() && !s.ScheduledAt.Before(r.Mark) {
			i += len(mix)
		}
		st := &out[i]
		st.Scheduled++
		switch {
		case s.Dropped:
			st.Dropped++
			continue
		case s.Code == "":
			st.Succeeded++
		default:
			st.Errors[s.Code]++
		}
		st.Finished++
		lat[i] = append(lat[i], s.Latency)
	}
	for i := range out {
		if l := lat[i]; len(l) > 0 {
			slices.Sort(l)
			out[i].P50, out[i].P95, out[i].P99 = rank(l, 50), rank(l, 95), rank(l, 99)
		}
	}
	return out
}

// rank is the nearest-rank percentile p of sorted l (len(l) > 0).
func rank(l []time.Duration, p int) time.Duration {
	i := (p*len(l) + 99) / 100 // ceil(p/100 · n)
	return l[max(i, 1)-1]
}

// CompletedQPS is the successful queries per second over the replay.
func (r Result) CompletedQPS() float64 {
	span := r.End.Sub(r.Start)
	if span <= 0 {
		return 0
	}
	ok := 0
	for _, s := range r.Samples {
		if !s.Dropped && s.Code == "" {
			ok++
		}
	}
	return float64(ok) / span.Seconds()
}
