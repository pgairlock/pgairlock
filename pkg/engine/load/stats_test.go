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
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	r := Result{Start: t0, Mark: at(1000), End: at(2000)}
	// Baseline: 100 reads at 1..100 ms latency, one write dropped.
	for i := 1; i <= 100; i++ {
		r.Samples = append(r.Samples, Sample{Query: 0, ScheduledAt: at(i), Latency: time.Duration(i) * time.Millisecond})
	}
	r.Samples = append(r.Samples, Sample{Query: 1, ScheduledAt: at(500), Dropped: true})
	// Migration window: writes time out or hit lock_timeout; one succeeds.
	r.Samples = append(r.Samples,
		Sample{Query: 1, ScheduledAt: at(1000), Latency: 100 * time.Millisecond, Code: "57014"},
		Sample{Query: 1, ScheduledAt: at(1100), Latency: 100 * time.Millisecond, Code: "57014"},
		Sample{Query: 1, ScheduledAt: at(1200), Latency: 50 * time.Millisecond, Code: "55P03"},
		Sample{Query: 1, ScheduledAt: at(1900), Latency: 2 * time.Millisecond},
	)
	got := r.Stats(mix)
	if len(got) != 4 {
		t.Fatalf("%d stats, want query × phase = 4: %+v", len(got), got)
	}
	br, bw, mr, mw := got[0], got[1], got[2], got[3]
	if br.Query != "read" || br.Phase != Baseline || bw.Query != "write" || mr.Phase != Migration || mw.Query != "write" {
		t.Fatalf("order: %+v", got)
	}
	if br.Finished != 100 || br.Succeeded != 100 || br.P50 != 50*time.Millisecond || br.P95 != 95*time.Millisecond || br.P99 != 99*time.Millisecond {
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
}

// Without a mark the whole replay is baseline; an empty replay has no rate.
func TestStatsNoMark(t *testing.T) {
	t0 := time.Now()
	r := Result{Start: t0, End: t0.Add(time.Second), Samples: []Sample{{Query: 1, ScheduledAt: t0, Latency: time.Millisecond}}}
	got := r.Stats(mix)
	if got[1].Phase != Baseline || got[1].Finished != 1 || got[3].Finished != 0 {
		t.Fatalf("%+v", got)
	}
	if (Result{}).CompletedQPS() != 0 {
		t.Fatal("empty replay has a rate")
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
