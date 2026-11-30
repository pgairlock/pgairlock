package rehearse

import (
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/load"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// When the global sample cap ran out before a query/phase kept any latency,
// its percentiles are unknown, not 0 ms: they are omitted, its
// workload_latency_samples is 0, and the sampled warning names it.
func TestRecordReplay_NoSamplesNoPercentiles(t *testing.T) {
	start := time.Now()
	res := load.Result{QPS: 10, Concurrency: 1, Start: start, Mark: start.Add(time.Second), End: start.Add(2 * time.Second), Succeeded: 30, Unrecorded: 10,
		Stats: []load.Stats{
			{Query: "a", Phase: load.Baseline, Scheduled: 20, Finished: 20, Succeeded: 20, Errors: map[string]int{}, P50: time.Millisecond, P95: 2 * time.Millisecond, P99: 3 * time.Millisecond, LatencySamples: 20},
			{Query: "a", Phase: load.Migration, Scheduled: 10, Finished: 10, Succeeded: 10, Errors: map[string]int{}, LatencySamples: 0, Sampled: true},
		}}
	r := &run{o: Options{Workload: &workload.Config{OfferedQPS: 10, Concurrency: 1}}, b: &book{}}
	var tr proof.Trial
	r.recordReplay(&tr, res)
	got := map[string]string{}
	for _, o := range r.b.obs {
		got[o.Type+" "+o.Subject] = o.Value.String()
	}
	for _, typ := range []string{"workload_latency_p50_ms", "workload_latency_p95_ms", "workload_latency_p99_ms"} {
		if _, ok := got[typ+" a@migration"]; ok {
			t.Errorf("%s a@migration recorded without latency samples: %v", typ, got)
		}
		if _, ok := got[typ+" a@baseline"]; !ok {
			t.Errorf("%s a@baseline missing: %v", typ, got)
		}
	}
	if v, ok := got["workload_latency_samples a@migration"]; !ok || v != "0" {
		t.Errorf("workload_latency_samples a@migration = %q (present %v), want 0", v, ok)
	}
	found := false
	for _, w := range r.warnings {
		found = found || strings.Contains(w.What, "sampled") && strings.Contains(w.What, "a@migration")
	}
	if !found {
		t.Errorf("sampled warning does not name a@migration: %+v", r.warnings)
	}
}
