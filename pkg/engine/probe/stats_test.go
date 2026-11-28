package probe

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func sample(schedMs, lateMs, durMs int) Sample {
	s := t0.Add(time.Duration(schedMs) * time.Millisecond)
	return Sample{
		ScheduledAt: s,
		StartedAt:   s.Add(time.Duration(lateMs) * time.Millisecond),
		Duration:    time.Duration(durMs) * time.Millisecond,
	}
}

func TestSummarizeEmpty(t *testing.T) {
	st := Summarize(nil, 10*time.Millisecond)
	if st.Count != 0 || st.MaxStall != 0 || st.P95 != 0 || len(st.Gaps) != 0 {
		t.Fatalf("empty summary not zero: %+v", st)
	}
	if st.Complete() {
		t.Fatal("an empty series must not count as complete evidence")
	}
}

func TestSummarizeMaxAndP95(t *testing.T) {
	var ss []Sample
	// 100 samples: durations 1..100 ms, all on time.
	for i := 1; i <= 100; i++ {
		ss = append(ss, sample(i*10, 0, i))
	}
	st := Summarize(ss, 10*time.Millisecond)
	if st.Count != 100 {
		t.Fatalf("count = %d", st.Count)
	}
	if st.MaxStall != 100*time.Millisecond {
		t.Fatalf("max = %v", st.MaxStall)
	}
	// nearest-rank p95 of 1..100 is 95.
	if st.P95 != 95*time.Millisecond {
		t.Fatalf("p95 = %v", st.P95)
	}
	if len(st.Gaps) != 0 || st.Errors != 0 || st.LowerBound {
		t.Fatalf("unexpected gaps/errors: %+v", st)
	}
	if !st.Complete() {
		t.Fatal("clean series must be complete")
	}
}

func TestSummarizeGapIsLateStartBeyondTwoIntervals(t *testing.T) {
	ss := []Sample{
		sample(0, 0, 1),
		sample(10, 20, 1), // exactly 2x late: not a gap
		sample(20, 21, 1), // > 2x late: gap
		sample(30, 500, 1),
	}
	st := Summarize(ss, 10*time.Millisecond)
	if len(st.Gaps) != 2 {
		t.Fatalf("gaps = %+v", st.Gaps)
	}
	if st.Gaps[0].Late != 21*time.Millisecond || st.Gaps[1].Late != 500*time.Millisecond {
		t.Fatalf("gap lateness wrong: %+v", st.Gaps)
	}
	if st.MaxGap != 500*time.Millisecond {
		t.Fatalf("max gap = %v", st.MaxGap)
	}
	if st.Complete() {
		t.Fatal("a series with sampling gaps is not complete evidence")
	}
}

func TestSampleJSONKeepsError(t *testing.T) {
	s := sample(0, 0, 5)
	s.Err = errors.New("boom")
	b, err := s.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"error":"boom"`) || !strings.Contains(string(b), `"duration_ms":5`) {
		t.Fatalf("json = %s", b)
	}
}

func TestSummarizeErrorsAndLowerBound(t *testing.T) {
	ok := sample(0, 0, 2)
	bad := sample(10, 0, 3)
	bad.Err = errors.New("boom")
	timeout := sample(20, 0, 60000)
	timeout.Err = errors.New("canceling statement due to statement timeout")
	timeout.LowerBound = true
	st := Summarize([]Sample{ok, bad, timeout}, 10*time.Millisecond)
	if st.Errors != 2 {
		t.Fatalf("errors = %d, want 2 (errors are never dropped)", st.Errors)
	}
	if !st.LowerBound {
		t.Fatal("lower bound flag lost")
	}
	// Errored samples still count towards the stall: a failed probe is never a short stall.
	if st.MaxStall != 60*time.Second {
		t.Fatalf("max = %v", st.MaxStall)
	}
	if st.Complete() {
		t.Fatal("a series with errors is not complete evidence")
	}
}
