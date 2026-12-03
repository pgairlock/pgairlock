package probe

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Sample is one probe execution.
type Sample struct {
	ScheduledAt time.Time
	StartedAt   time.Time
	Duration    time.Duration
	// Err is the error returned by the probe statement, if any. Errors are recorded, never dropped.
	Err error
	// LowerBound is true when the probe hit its statement_timeout: the real stall is at least Duration.
	LowerBound bool
	// Backend is the connection the statement ran on (zero when there was none).
	Backend Backend
	// ExecStart and ExecEnd bracket the probe statement on the client clock
	// (a reconnect, if any, comes before ExecStart). Not part of the JSON form.
	ExecStart, ExecEnd time.Time
	// Reconnected is true when this sample replaced a broken connection first.
	Reconnected bool
	// Lock is the sample's lock-wait estimate, set by WithLockWaits; nil means
	// unknown, never zero. Not part of the JSON form.
	Lock *SampleLockWait
}

// Gap is a sample that started more than two intervals after it was scheduled.
type Gap struct {
	ScheduledAt time.Time
	Late        time.Duration
}

// Stats summarizes one probe series.
type Stats struct {
	Count      int
	Errors     int
	LowerBound bool
	MaxStall   time.Duration
	P95        time.Duration
	Gaps       []Gap
	MaxGap     time.Duration
}

// Complete reports whether the series is usable as evidence on its own:
// at least one sample, no errors, no timeouts and no sampling gaps.
func (s Stats) Complete() bool {
	return s.Count > 0 && s.Errors == 0 && !s.LowerBound && len(s.Gaps) == 0
}

// Summarize computes max stall, nearest-rank p95 and sampling gaps.
// The stall of a sample is its duration; errored samples are included, so a
// failing probe is never reported as a short stall.
func Summarize(samples []Sample, interval time.Duration) Stats {
	st := Stats{Count: len(samples)}
	if len(samples) == 0 {
		return st
	}
	durs := make([]time.Duration, 0, len(samples))
	for _, s := range samples {
		durs = append(durs, s.Duration)
		if s.Duration > st.MaxStall {
			st.MaxStall = s.Duration
		}
		if s.Err != nil {
			st.Errors++
		}
		if s.LowerBound {
			st.LowerBound = true
		}
		if late := s.StartedAt.Sub(s.ScheduledAt); late > 2*interval {
			st.Gaps = append(st.Gaps, Gap{ScheduledAt: s.ScheduledAt, Late: late})
			if late > st.MaxGap {
				st.MaxGap = late
			}
		}
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	st.P95 = durs[nearestRank(len(durs), 0.95)]
	return st
}

// MarshalJSON renders a sample with its error as text (an error value would otherwise encode as {}).
func (s Sample) MarshalJSON() ([]byte, error) {
	var msg string
	if s.Err != nil {
		msg = s.Err.Error()
	}
	return json.Marshal(struct {
		ScheduledAt time.Time `json:"scheduled_at"`
		StartedAt   time.Time `json:"started_at"`
		DurationMs  float64   `json:"duration_ms"`
		Error       string    `json:"error,omitempty"`
		LowerBound  bool      `json:"lower_bound"`
	}{s.ScheduledAt, s.StartedAt, float64(s.Duration.Microseconds()) / 1000, msg, s.LowerBound})
}

// nearestRank returns the 0-based index of percentile p by the nearest-rank method.
func nearestRank(n int, p float64) int {
	r := int(p*float64(n) + 0.999999999)
	if r < 1 {
		r = 1
	}
	if r > n {
		r = n
	}
	return r - 1
}

// CoverageTolerance is the longest hole in a probe series' coverage of the
// migration window that still counts as covered: min(2 x interval, budget/10).
// Two intervals is the schedule's own spacing; a tenth of the stall budget
// keeps any tolerated hole far below what the budget measures (a stalled
// probe extends its own sample, so a stall never hides in a hole). No budget
// means no tolerance.
func CoverageTolerance(interval, budget time.Duration) time.Duration {
	return max(0, min(2*interval, budget/10))
}

// Uncovered reports the first part of [start, end] that no sample covers, or
// the empty string when the series covers the whole window. A sample covers
// [ScheduledAt, StartedAt+Duration]; holes up to tolerance are allowed (see
// CoverageTolerance). An empty series covers nothing.
func Uncovered(samples []Sample, start, end time.Time, tolerance time.Duration) string {
	if len(samples) == 0 {
		return "no samples"
	}
	sorted := append([]Sample(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ScheduledAt.Before(sorted[j].ScheduledAt) })
	slack := tolerance
	covered := start
	for _, s := range sorted {
		if s.ScheduledAt.After(end) {
			break
		}
		if s.ScheduledAt.Sub(covered) > slack {
			return fmt.Sprintf("no sample between %s and %s", covered.Format(time.RFC3339Nano), s.ScheduledAt.Format(time.RFC3339Nano))
		}
		if f := s.StartedAt.Add(s.Duration); f.After(covered) {
			covered = f
		}
	}
	if end.Sub(covered) > slack {
		return fmt.Sprintf("no sample after %s (window ends %s)", covered.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano))
	}
	return ""
}
