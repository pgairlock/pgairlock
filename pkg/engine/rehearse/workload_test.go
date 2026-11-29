package rehearse

import (
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
)

// The v0.1 workload is the probe series: offered QPS is what the schedule
// asks for (one probe per target per interval), completed QPS is the
// successful samples over the span the series cover.
func TestProbeWorkloadRates(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	series := func(n int, failEvery int) probe.Series {
		var s probe.Series
		for i := 0; i < n; i++ {
			at := t0.Add(time.Duration(i) * 10 * time.Millisecond)
			smp := probe.Sample{ScheduledAt: at, StartedAt: at, Duration: time.Millisecond}
			if failEvery > 0 && i%failEvery == 0 {
				smp.Err = errTest
			}
			s.Samples = append(s.Samples, smp)
		}
		return s
	}
	// Two series, 100 samples each over 991 ms; one series fails every 10th sample.
	w := probeWorkload([]probe.Series{series(100, 0), series(100, 10)}, 10*time.Millisecond)
	if w.OfferedQPS != 200 {
		t.Errorf("offered = %v, want 200", w.OfferedQPS)
	}
	want := 190 / 0.991
	if d := w.CompletedQPS - want; d > 0.01 || d < -0.01 {
		t.Errorf("completed = %v, want %.3f", w.CompletedQPS, want)
	}
	if z := probeWorkload(nil, 10*time.Millisecond); z.OfferedQPS != 0 || z.CompletedQPS != 0 {
		t.Errorf("no series: %+v", z)
	}
}

type testErr struct{}

func (testErr) Error() string { return "boom" }

var errTest error = testErr{}
