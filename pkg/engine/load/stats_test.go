package load

import (
	"reflect"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/workload"
)

var mix = []workload.Query{{Name: "read", Weight: 80}, {Name: "write", Weight: 20}}

func TestStatsPhasesErrorsPercentiles(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	ta := newTally(mix, 1000)
	// Baseline: 100 reads at 1..100 ms latency, one write dropped.
	for i := 1; i <= 100; i++ {
		ta.add(sample{query: 0, latency: time.Duration(i) * time.Millisecond}, false)
	}
	ta.add(sample{query: 1, dropped: true}, false)
	// Migration window: writes time out or hit lock_timeout; one succeeds.
	for _, s := range []sample{
		{query: 1, latency: 100 * time.Millisecond, code: "57014"},
		{query: 1, latency: 100 * time.Millisecond, code: "57014"},
		{query: 1, latency: 50 * time.Millisecond, code: "55P03"},
		{query: 1, latency: 2 * time.Millisecond},
	} {
		ta.add(s, true)
	}
	r := Result{Start: t0, End: t0.Add(2 * time.Second)}
	ta.finish(&r)
	got := r.Stats
	if len(got) != 4 {
		t.Fatalf("%d stats, want query × phase = 4: %+v", len(got), got)
	}
	br, bw, mr, mw := got[0], got[1], got[2], got[3]
	if br.Query != "read" || br.Phase != Baseline || bw.Query != "write" || mr.Phase != Migration || mw.Query != "write" {
		t.Fatalf("order: %+v", got)
	}
	if br.Finished != 100 || br.Succeeded != 100 || br.P50 != 50*time.Millisecond || br.P95 != 95*time.Millisecond || br.P99 != 99*time.Millisecond || br.LatencySamples != 100 || br.Sampled {
		t.Fatalf("baseline read %+v", br)
	}
	if bw.Dropped != 1 || bw.Finished != 0 || bw.Scheduled != 1 {
		t.Fatalf("baseline write %+v", bw)
	}
	if mr.Scheduled != 0 || mr.Finished != 0 {
		t.Fatalf("migration read %+v", mr)
	}
	if mw.Finished != 4 || mw.Succeeded != 1 || !reflect.DeepEqual(mw.Errors, map[string]int{"57014": 2, "55P03": 1}) || mw.P99 != 100*time.Millisecond || mw.P50 != 50*time.Millisecond {
		t.Fatalf("migration write %+v", mw)
	}
	// 101 successes over the 2 s replay.
	if q := r.CompletedQPS(); q < 50.49 || q > 50.51 {
		t.Fatalf("completed qps %v, want 50.5", q)
	}
	if (Result{}).CompletedQPS() != 0 {
		t.Fatal("empty replay has a rate")
	}
}

// Past the latency sample cap every outcome is still counted (totals and
// QPS cover the whole replay); only percentiles are computed from the
// retained latencies, and say so.
func TestStatsSampleCapCountsEveryOutcome(t *testing.T) {
	t0 := time.Now()
	ta := newTally(mix, 10)
	for i := 0; i < 100; i++ {
		code := ""
		if i%4 == 0 {
			code = "57014"
		}
		ta.add(sample{query: 0, latency: time.Millisecond, code: code}, false)
	}
	r := Result{Start: t0, End: t0.Add(time.Second)}
	ta.finish(&r)
	s := r.Stats[0]
	if s.Scheduled != 100 || s.Finished != 100 || s.Succeeded != 75 || s.Errors["57014"] != 25 {
		t.Fatalf("totals must count every outcome: %+v", s)
	}
	if s.LatencySamples != 10 || !s.Sampled || r.Unrecorded != 90 {
		t.Fatalf("latency sample cap: %+v, unrecorded %d", s, r.Unrecorded)
	}
	if q := r.CompletedQPS(); q != 75 {
		t.Fatalf("completed qps %v, want 75 (every success)", q)
	}
}

func TestLimits(t *testing.T) {
	wl := workload.Config{OfferedQPS: 1000000, Concurrency: 1024}
	qps, workers := Options{}.limits(wl)
	if qps != DefaultMaxQPS || workers != DefaultMaxConcurrency {
		t.Fatalf("defaults: %d qps, %d workers", qps, workers)
	}
	qps, workers = Options{MaxQPS: 10, MaxConcurrency: 2}.limits(workload.Config{OfferedQPS: 5, Concurrency: 8})
	if qps != 5 || workers != 2 {
		t.Fatalf("caps: %d qps, %d workers", qps, workers)
	}
}
