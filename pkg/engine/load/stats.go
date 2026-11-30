package load

import (
	"maps"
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

// Error codes without a server SQLSTATE.
const (
	CodeClient   = "client"   // connection or protocol error on the client
	CodeCanceled = "canceled" // the replay's context ended before the query did
)

// Result is a finished replay.
type Result struct {
	QPS, Concurrency int // effective (declared, capped by Options)
	// Start is the first slot; Mark the migration start (zero when Mark was
	// never called); End is taken after in-flight queries drained, so every
	// counted completion lies in [Start, End].
	Start, Mark, End time.Time
	// Stats has every query of the mix in the baseline, then every query in
	// the migration window. Counts cover every slot of the replay.
	Stats      []Stats
	Succeeded  int // successful queries, all phases
	Unrecorded int // finished queries whose latency is past MaxSamples
}

// Stats is one query in one phase.
type Stats struct {
	Query string
	Phase Phase
	// Scheduled = Finished + Dropped. Succeeded ≤ Finished. Dropped slots
	// were shed because every worker was busy and the queue was full.
	Scheduled, Finished, Succeeded, Dropped int
	Errors                                  map[string]int // by SQLSTATE, CodeClient or CodeCanceled
	// Nearest-rank percentiles of the latency (finished − scheduled, so
	// queue wait is included; a timed-out query counts with its time to the
	// error) over LatencySamples finished queries. Sampled is true when the
	// MaxSamples cap left out some finished queries. The percentiles are
	// zero, and meaningless, when LatencySamples is 0 (none finished, or the
	// cap ran out before this query and phase kept one).
	P50, P95, P99  time.Duration
	LatencySamples int
	Sampled        bool
}

// CompletedQPS is the successful queries per second over the replay.
func (r Result) CompletedQPS() float64 {
	span := r.End.Sub(r.Start)
	if span <= 0 {
		return 0
	}
	return float64(r.Succeeded) / span.Seconds()
}

// sample is one outcome of a slot.
type sample struct {
	query   int
	latency time.Duration
	code    string // "" on success
	dropped bool
}

// tally counts every outcome per query and phase, and keeps at most max latencies.
type tally struct {
	stats      []Stats
	lat        [][]time.Duration
	kept, max  int
	unrecorded int
	succeeded  int
}

func newTally(mix []workload.Query, max int) *tally {
	t := &tally{lat: make([][]time.Duration, 2*len(mix)), max: max}
	for _, ph := range []Phase{Baseline, Migration} {
		for _, q := range mix {
			t.stats = append(t.stats, Stats{Query: q.Name, Phase: ph, Errors: map[string]int{}})
		}
	}
	return t
}

func (t *tally) add(s sample, migration bool) {
	n := len(t.stats) / 2
	if s.query < 0 || s.query >= n {
		return
	}
	i := s.query
	if migration {
		i += n
	}
	st := &t.stats[i]
	st.Scheduled++
	switch {
	case s.dropped:
		st.Dropped++
		return
	case s.code == "":
		st.Succeeded++
		t.succeeded++
	default:
		st.Errors[s.code]++
	}
	st.Finished++
	if t.kept >= t.max {
		t.unrecorded++
		return
	}
	t.kept++
	t.lat[i] = append(t.lat[i], s.latency)
}

// finish computes the percentiles into r.
func (t *tally) finish(r *Result) {
	r.Stats, r.Succeeded, r.Unrecorded = make([]Stats, len(t.stats)), t.succeeded, t.unrecorded
	for i, st := range t.stats {
		st.Errors = maps.Clone(st.Errors)
		if l := slices.Clone(t.lat[i]); len(l) > 0 {
			slices.Sort(l)
			st.P50, st.P95, st.P99 = rank(l, 50), rank(l, 95), rank(l, 99)
		}
		st.LatencySamples = len(t.lat[i])
		st.Sampled = st.LatencySamples < st.Finished
		r.Stats[i] = st
	}
}

// rank is the nearest-rank percentile p of sorted l (len(l) > 0).
func rank(l []time.Duration, p int) time.Duration {
	i := (p*len(l) + 99) / 100 // ceil(p/100 · n)
	return l[max(i, 1)-1]
}
