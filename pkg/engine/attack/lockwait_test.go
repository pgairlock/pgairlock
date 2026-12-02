package attack

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

var lt0 = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func lms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

var lockBackend = probe.Backend{PID: 101, Gen: 1}

// execSample is a probe sample executing over [from, to] ms after lt0.
func execSample(from, to float64) probe.Sample {
	s := lt0.Add(lms(from))
	return probe.Sample{ScheduledAt: s, StartedAt: s, Duration: lms(to - from), ExecStart: s, ExecEnd: lt0.Add(lms(to)), Backend: lockBackend}
}

// pollsOver are 1 ms-wide polls every 5 ms over [from, to] ms (one clock),
// seeing the backend in a relation lock wait during [waitFrom, waitTo) ms.
func pollsOver(samples []probe.Sample, from, to, waitFrom, waitTo float64) []probe.Poll {
	var out []probe.Poll
	for tb := from; tb <= to; tb += 5 {
		p := probe.Poll{ClientBefore: lt0.Add(lms(tb)), ClientAfter: lt0.Add(lms(tb)), TBefore: lt0.Add(lms(tb)), TAfter: lt0.Add(lms(tb + 1)),
			Watched: []probe.Backend{lockBackend}}
		a := probe.Activity{PID: lockBackend.PID, State: "idle"}
		for _, s := range samples {
			if r := lt0.Add(lms(tb)); !r.Before(s.ExecStart) && r.Before(s.ExecEnd) {
				a.State, a.QueryStart = "active", s.ExecStart
			}
		}
		if waitFrom <= tb && tb < waitTo {
			ws := lt0.Add(lms(waitFrom))
			a.WaitEventType, a.WaitEvent = "Lock", "relation"
			p.Locks = []probe.LockRow{{PID: lockBackend.PID, Target: "relation/5/16384////////", WaitStart: &ws, Blockers: []int32{202}}}
		}
		p.Activity = []probe.Activity{a}
		out = append(out, p)
	}
	return out
}

func validObservation(t *testing.T, o proof.Observation) {
	t.Helper()
	o.ID = "O-1"
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate("observation.v1.json", b); err != nil {
		t.Fatalf("observation does not validate: %v\n%s", err, b)
	}
}

// PR 3 of #98: the mapping from a series' lock-wait estimate to its
// probe_lock_wait_ms observation (spec "Observations").
func TestLockWaitObservation_Mapping(t *testing.T) {
	s := probe.Series{Target: probe.Target{Kind: probe.Write, Table: "public.t"},
		Samples: []probe.Sample{execSample(0, 10), execSample(10, 320), execSample(320, 330)}}
	lw := probe.LockWait{Lower: lms(250.5), Upper: lms(261), Cumulative: lms(252), Complete: true, WaitEvent: "relation",
		Blockers: []int32{202, 303}, PollMedian: lms(5), PollMax: lms(9.25),
		Samples: []probe.SampleLockWait{{}, {Lower: lms(250.5), Upper: lms(261)}, {}}}
	o := LockWaitObservation(s, lw)
	if o.Type != proof.ObsProbeLockWait || o.Probe != proof.ProbeWrite || o.Subject != "public.t" || o.Error != "" {
		t.Fatalf("identity: %+v", o)
	}
	if o.Value == nil || *o.Value != "250.5" || *o.LowerBoundMS != "250.5" || *o.UpperBoundMS != "261" || *o.CumulativeMS != "252" {
		t.Fatalf("bounds: value %v lower %v upper %v cumulative %v", o.Value, o.LowerBoundMS, o.UpperBoundMS, o.CumulativeMS)
	}
	if o.PollMS == nil || o.PollMS.Median != "5" || o.PollMS.Max != "9.25" || o.Coverage != proof.CoverageComplete || o.CoverageReason != "" {
		t.Fatalf("poll/coverage: %+v %q %q", o.PollMS, o.Coverage, o.CoverageReason)
	}
	if o.WaitEvent != "relation" || !slices.Equal(o.Blockers, []int64{202, 303}) {
		t.Fatalf("wait event %q blockers %v", o.WaitEvent, o.Blockers)
	}
	if o.StartedAt != Ts(s.Samples[1].StartedAt) {
		t.Fatalf("started_at %s, want the sample with the longest lock wait (%s)", o.StartedAt, Ts(s.Samples[1].StartedAt))
	}
	validObservation(t, o)

	lw.Complete, lw.Reason = false, "sample 1: probe reconnected"
	o = LockWaitObservation(s, lw)
	if o.Coverage != proof.CoverageIncomplete || o.CoverageReason != "sample 1: probe reconnected" {
		t.Fatalf("incomplete: %q %q", o.Coverage, o.CoverageReason)
	}
	validObservation(t, o)

	// No lock wait seen: no wait event, no blockers (the schema forbids empty ones).
	o = LockWaitObservation(s, probe.LockWait{Upper: lms(9), Complete: true, PollMedian: lms(5), PollMax: lms(6), Samples: make([]probe.SampleLockWait, 3)})
	if *o.Value != "0" || o.WaitEvent != "" || o.Blockers != nil {
		t.Fatalf("quiet series: %+v", o)
	}
	validObservation(t, o)
}

// A sampler failure is the observation's error (never a zero lock wait); a
// proven lower bound is kept, so a break survives the failure (L-AC3c), and
// without one nothing but the error is recorded.
func TestLockWaitObservation_SamplerError(t *testing.T) {
	s := probe.Series{Target: probe.Target{Kind: probe.Read, Table: "public.t"}, Samples: []probe.Sample{execSample(0, 400)}}
	drop := errors.New("lock sampler: pg_locks: connection reset")
	o := LockWaitObservation(s, probe.LockWait{Lower: lms(280), Upper: lms(400), WaitEvent: "relation", Blockers: []int32{7},
		SamplerErr: drop, Samples: []probe.SampleLockWait{{Lower: lms(280)}}})
	if !strings.Contains(o.Error, "connection reset") || o.Value != nil || o.LowerBoundMS == nil || *o.LowerBoundMS != "280" {
		t.Fatalf("break then drop: %+v", o)
	}
	if o.UpperBoundMS != nil || o.Coverage != "" || o.PollMS != nil {
		t.Fatalf("a failed observation claims more than its proven lower bound: %+v", o)
	}
	validObservation(t, o)

	o = LockWaitObservation(s, probe.LockWait{Upper: lms(400), SamplerErr: drop, Samples: make([]probe.SampleLockWait, 1)})
	if o.Error == "" || o.Value != nil || o.LowerBoundMS != nil || o.WaitEvent != "" {
		t.Fatalf("drop without a break: %+v", o)
	}
	validObservation(t, o)
}

// RecordProbeLocks cites the series' probe_lock_wait_ms next to its
// probe_stall_ms, built over exactly the judged samples of the window, and
// judges the series on it: a long total latency without a lock wait holds, a
// lock wait over the budget breaks.
func TestRecordProbeLocks_CitesLockWaitOfTheJudgedSamples(t *testing.T) {
	samples := []probe.Sample{execSample(0, 300), execSample(400, 410), execSample(410, 760), execSample(760, 770)}
	s := probe.Series{Target: probe.Target{Kind: probe.Write, Table: "public.t"}, Samples: samples}
	start, end := lt0.Add(lms(405)), lt0.Add(lms(765)) // the migration; the first sample is warm-up
	budget, iv, tol := lms(200), lms(10), lms(20)
	cases := []struct {
		name             string
		waitFrom, waitTo float64
		want             proof.InvariantStatus
	}{
		{"350 ms total latency without a lock wait holds", -1, -1, proof.StatusHeld},
		{"lock wait over the budget in the window breaks", 420, 700, proof.StatusBroken},
		{"lock wait in the warm-up sample is not judged", 10, 290, proof.StatusHeld},
	}
	for _, c := range cases {
		add, obs := recorder()
		lp := LockPolls{Polls: pollsOver(samples, 0, 800, c.waitFrom, c.waitTo), Interval: probe.DefaultLockPollInterval}
		ids := RecordProbeLocks(add, s, iv, tol, budget, start, end, lp)
		if ids.Max <= 300 {
			t.Fatalf("%s: total latency %v ms, the fixture needs it over the budget", c.name, ids.Max)
		}
		if got := ids.LockStatus(); got != c.want {
			t.Errorf("%s: status %s, want %s (%+v)", c.name, got, c.want, ids)
		}
		ev := ids.Evidence()
		if len(ev) < 2 || ev[0] != ids.Stall || ev[1] != ids.LockWait {
			t.Fatalf("%s: evidence %v, want the stall then the lock wait", c.name, ev)
		}
		var stall, lock proof.Observation
		for _, o := range *obs {
			switch o.ID {
			case ids.Stall:
				stall = o
			case ids.LockWait:
				lock = o
			}
		}
		if lock.Type != proof.ObsProbeLockWait || lock.Probe != stall.Probe || lock.Subject != stall.Subject {
			t.Fatalf("%s: lock observation %+v does not match the series %+v", c.name, lock, stall)
		}
		validObservation(t, lock)
	}
}

// A sampler that never started leaves every series of its window failed:
// unobserved, never held.
func TestRecordProbeLocks_SamplerFailureIsUnobserved(t *testing.T) {
	samples := []probe.Sample{execSample(0, 10), execSample(10, 20)}
	s := probe.Series{Target: probe.Target{Kind: probe.Read, Table: "public.t"}, Samples: samples}
	add, obs := recorder()
	ids := RecordProbeLocks(add, s, lms(10), lms(20), lms(200), lt0, lt0.Add(lms(20)), LockPolls{Err: errors.New("lock sampler: connect: refused")})
	if ids.LockStatus() != proof.StatusUnobserved || ids.LockWait == "" {
		t.Fatalf("%+v", ids)
	}
	for _, o := range *obs {
		if o.ID == ids.LockWait && (o.Error == "" || o.Value != nil) {
			t.Fatalf("failed sampler recorded as a measurement: %+v", o)
		}
	}
}

// With incomplete coverage the written upper bound is the series' longest
// judged sample latency, never less: the reader may then hold the budget on
// it (2026-12-02), since a lock wait never exceeds its sample's latency.
// Review of #288: a completely covered long sample keeps its proven bound; only
// incomplete samples fall back to their total latency.
func TestRecordLockWait_MixedSeriesKeepsCompleteBounds(t *testing.T) {
	samples := []probe.Sample{execSample(0, 40), execSample(40, 390)}
	s := probe.Series{Target: probe.Target{Kind: probe.Write, Table: "public.t"}, Samples: samples}
	add, _ := recorder()
	// Polls start at 30 ms: the 40 ms sample has a gap (incomplete), the 350 ms one is fully covered without lock waits.
	lp := LockPolls{Polls: pollsOver(samples, 30, 390, -1, -1), Interval: probe.DefaultLockPollInterval}
	_, lw, verdict := RecordLockWait(add, s, lp, lms(200))
	if lw.Samples[1].Complete != true || lw.Samples[0].Complete {
		t.Fatalf("fixture: coverage %v/%v, want incomplete then complete", lw.Samples[0].Complete, lw.Samples[1].Complete)
	}
	if lw.Upper > lms(200) || verdict != probe.LockHeld {
		t.Errorf("upper %v verdict %s, want held within 200 ms (the 350 ms sample is fully covered without lock waits)", lw.Upper, verdict)
	}
}

func TestRecordProbeLocks_IncompleteUpperIsTotalLatency(t *testing.T) {
	samples := []probe.Sample{execSample(0, 10), execSample(10, 130), execSample(130, 140)}
	s := probe.Series{Target: probe.Target{Kind: probe.Write, Table: "public.t"}, Samples: samples}
	for _, c := range []struct {
		name   string
		budget float64
		want   proof.InvariantStatus
	}{
		{"total within budget is held", 200, proof.StatusHeld},
		{"total over budget is unobserved", 100, proof.StatusUnobserved},
	} {
		add, obs := recorder()
		// Polls only up to 40 ms: every later sample has a gap, so coverage is incomplete.
		lp := LockPolls{Polls: pollsOver(samples, 0, 40, -1, -1), Interval: probe.DefaultLockPollInterval}
		ids := RecordProbeLocks(add, s, lms(10), lms(20), lms(c.budget), lt0, lt0.Add(lms(140)), lp)
		var lock proof.Observation
		for _, o := range *obs {
			if o.ID == ids.LockWait {
				lock = o
			}
		}
		if lock.Coverage != proof.CoverageIncomplete || lock.UpperBoundMS == nil || *lock.UpperBoundMS != "120" {
			t.Fatalf("%s: coverage %q upper %v, want incomplete with upper = the 120 ms sample", c.name, lock.Coverage, lock.UpperBoundMS)
		}
		if got := ids.LockStatus(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
