package probe

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// Lock-wait sampling (spec 2026-12-01-lock-attributed-stalls): a sampler polls
// the probe backends' heavyweight-lock waits and a pure estimator turns the
// polls into per-sample bounds on the longest single lock-wait episode.

// Backend is one probe connection: its server PID and the connection
// generation, which the probe increments on every (re)connect.
type Backend struct {
	PID int32
	Gen uint64
}

// DefaultLockPollInterval is the sampler's poll interval.
const DefaultLockPollInterval = 5 * time.Millisecond

// Activity is one pg_stat_activity row of a watched backend.
type Activity struct {
	PID           int32
	WaitEventType string
	WaitEvent     string
	State         string
	QueryStart    time.Time // zero when NULL
}

// LockRow is one ungranted pg_locks row of a watched backend.
type LockRow struct {
	PID       int32
	Target    string     // locktype and lock-target identity
	WaitStart *time.Time // nil while the server has not recorded it yet
	Blockers  []int32    // pg_blocking_pids
}

// Poll is one autocommit poll. TBefore and TAfter are server
// clock_timestamp() values read in their own statements before and after the
// activity and lock reads; ClientBefore and ClientAfter are the client clock
// around the TBefore statement, used to map probe samples onto server time.
type Poll struct {
	ClientBefore, ClientAfter time.Time
	TBefore, TAfter           time.Time
	Watched                   []Backend
	Activity                  []Activity
	Locks                     []LockRow
}

// PollSource takes one poll of the given backends.
type PollSource interface {
	Poll(ctx context.Context, watch []Backend) (Poll, error)
}

// Sampler polls a PollSource until stopped or until a poll fails; a failed
// poll ends sampling (the sampler is dropped) and is reported by Stop.
type Sampler struct {
	src      PollSource
	live     func() []Backend
	interval time.Duration
	closer   func()
	stop     chan struct{}
	done     chan struct{}
	polls    []Poll
	err      error
	once     sync.Once
}

// StartSampler starts polling src every interval for the backends live returns.
func StartSampler(src PollSource, live func() []Backend, interval time.Duration) *Sampler {
	if interval <= 0 {
		interval = DefaultLockPollInterval
	}
	s := &Sampler{src: src, live: live, interval: interval, stop: make(chan struct{}), done: make(chan struct{})}
	go s.loop()
	return s
}

func (s *Sampler) loop() {
	defer close(s.done)
	next := time.Now()
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		if d := time.Until(next); d > 0 {
			t.Reset(d)
			select {
			case <-s.stop:
				return
			case <-t.C:
			}
		}
		select {
		case <-s.stop:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second+10*s.interval)
		p, err := s.src.Poll(ctx, s.live())
		cancel()
		if err != nil {
			s.err = err
			return
		}
		s.polls = append(s.polls, p)
		next = next.Add(s.interval)
		if now := time.Now(); next.Before(now) {
			next = now
		}
	}
}

// Stop ends sampling after the poll in progress and returns every poll and
// the error that dropped the sampler, if any.
func (s *Sampler) Stop() ([]Poll, error) {
	s.once.Do(func() { close(s.stop) })
	<-s.done
	if s.closer != nil {
		s.closer()
		s.closer = nil
	}
	return s.polls, s.err
}

// SampleLockWait is the lock-wait estimate of one probe sample.
type SampleLockWait struct {
	Lower, Upper time.Duration // bounds on the longest single lock-wait episode
	Cumulative   time.Duration // sum of observed episode lower bounds (observation only)
	Complete     bool
	Reason       string // why coverage is incomplete
	WaitEvent    string
	Blockers     []int32
	SamplerErr   error // the sampler was dropped: only Lower is proven
}

// LockWait is the lock-wait estimate of one probe series.
type LockWait struct {
	Lower, Upper time.Duration // maxima over the samples
	Cumulative   time.Duration // largest per-sample cumulative lock wait
	Complete     bool          // every sample had complete coverage
	Reason       string        // first incompleteness reason
	WaitEvent    string        // of the longest observed episode
	Blockers     []int32       // of the longest observed episode
	PollMedian   time.Duration // achieved poll interval
	PollMax      time.Duration
	SamplerErr   error // the sampler was dropped
	Samples      []SampleLockWait
}

// LockVerdict is the outcome of a stall budget judged on lock waits.
type LockVerdict string

// Lock-wait verdicts (spec "Verdict").
const (
	LockBroken     LockVerdict = "broken"
	LockHeld       LockVerdict = "held"
	LockUnobserved LockVerdict = "unobserved"
)

// EstimateLockWait computes lock-wait bounds for the samples of one series
// from the sampler's polls (spec "Estimator and uncertainty"). interval is
// the sampler's configured interval. Missing data is unknown, never zero: an
// incomplete sample's upper bound is its total latency.
func EstimateLockWait(samples []Sample, polls []Poll, interval time.Duration, samplerErr error) LockWait {
	polls = slices.Clone(polls)
	slices.SortFunc(polls, func(a, b Poll) int { return a.TBefore.Compare(b.TBefore) })
	lw := LockWait{Complete: len(samples) > 0, SamplerErr: samplerErr}
	if len(samples) == 0 {
		lw.Reason = "no samples"
	}
	lw.PollMedian, lw.PollMax = pollSpacing(polls)
	lo, hi, mapped := clockOffset(polls)
	longest := time.Duration(-1)
	for i, s := range samples {
		r := estimateSample(s, polls, interval, lo, hi, mapped)
		r.SamplerErr = samplerErr
		lw.Samples = append(lw.Samples, r)
		lw.Upper, lw.Cumulative = max(lw.Upper, r.Upper), max(lw.Cumulative, r.Cumulative)
		if r.Lower > longest {
			longest, lw.Lower, lw.WaitEvent, lw.Blockers = r.Lower, r.Lower, r.WaitEvent, r.Blockers
		}
		if !r.Complete && lw.Complete {
			lw.Complete, lw.Reason = false, fmt.Sprintf("sample %d: %s", i, r.Reason)
		}
	}
	return lw
}

// WithLockWaits returns a copy of samples, each with its lock-wait estimate
// (see EstimateLockWait), for a decision that looks at single samples.
func WithLockWaits(samples []Sample, polls []Poll, interval time.Duration, samplerErr error) []Sample {
	out := slices.Clone(samples)
	lw := EstimateLockWait(samples, polls, interval, samplerErr)
	for i := range out {
		out[i].Lock = &lw.Samples[i]
	}
	return out
}

// Judge applies the spec's verdict rules to a series' lock-wait estimate: a
// proven break (lower bound over budget) is never undone; held needs samples,
// no sampler failure and an upper bound within the budget. With incomplete
// coverage the upper bound is the sample's total latency, which a lock wait
// never exceeds, so held is still proven (2026-12-02).
func Judge(lw LockWait, budget time.Duration) LockVerdict {
	switch {
	case lw.Lower > budget:
		return LockBroken
	case len(lw.Samples) > 0 && lw.SamplerErr == nil && lw.Upper <= budget:
		return LockHeld
	default:
		return LockUnobserved
	}
}

// clockOffset bounds server-minus-client clock offset by intersecting, over
// all polls, the window in which TBefore was read. An empty intersection
// (clock step or drift) means samples cannot be placed on server time.
func clockOffset(polls []Poll) (lo, hi time.Duration, ok bool) {
	for i, p := range polls {
		l, h := p.TBefore.Sub(p.ClientAfter), p.TBefore.Sub(p.ClientBefore)
		if i == 0 {
			lo, hi = l, h
		}
		lo, hi = max(lo, l), min(hi, h)
	}
	return lo, hi, len(polls) > 0 && lo <= hi
}

func pollSpacing(polls []Poll) (median, maxd time.Duration) {
	var d []time.Duration
	for i := 1; i < len(polls); i++ {
		d = append(d, polls[i].TBefore.Sub(polls[i-1].TBefore))
	}
	if len(d) == 0 {
		return 0, 0
	}
	slices.Sort(d)
	return d[len(d)/2], d[len(d)-1]
}

type episode struct {
	start    time.Time
	last     int // index of the last poll that saw it
	event    string
	blockers []int32
}

func estimateSample(s Sample, polls []Poll, interval, lo, hi time.Duration, mapped bool) SampleLockWait {
	total := s.Duration
	fail := func(reason string) SampleLockWait {
		return SampleLockWait{Upper: total, Reason: reason}
	}
	switch {
	case s.Backend.PID == 0:
		return fail("no backend")
	case !mapped:
		return fail("no polls to place the sample on server time")
	}
	// The execution interval on server time, widened by the offset uncertainty.
	start, end := s.ExecStart.Round(0).Add(lo), s.ExecEnd.Round(0).Add(hi)
	total = max(total, end.Sub(start))
	r := SampleLockWait{Complete: true}
	// Incomplete coverage widens the upper bound but keeps the proven lower bound.
	incomplete := func(reason string) {
		if r.Complete {
			r.Complete, r.Reason = false, reason
		}
	}
	if s.Reconnected {
		incomplete("probe reconnected")
	}
	eps := map[string]*episode{}
	var order []string
	settled := map[int]bool{} // polls that can show an episode is over
	// bounds holds the polls that are boundaries for unseen episodes.
	type span struct{ before, after time.Time }
	bounds := []span{{start, start}}
	prevBefore := start
	for i, p := range polls {
		if !p.TAfter.After(start) || !p.TBefore.Before(end) {
			continue
		}
		inside := !p.TBefore.Before(start) && !p.TAfter.After(end)
		watched := slices.Contains(p.Watched, s.Backend)
		if !inside {
			if !watched {
				continue
			}
		} else {
			if p.TBefore.Sub(prevBefore) > 3*interval {
				incomplete(fmt.Sprintf("poll gap %v over 3x the interval", p.TBefore.Sub(prevBefore)))
			}
			prevBefore = p.TBefore
			if !watched {
				incomplete("poll did not watch the sample's backend (pid/generation changed)")
				continue
			}
		}
		var act *Activity
		for j := range p.Activity {
			if p.Activity[j].PID == s.Backend.PID {
				act = &p.Activity[j]
			}
		}
		if inside && act == nil {
			incomplete("poll returned no row for the backend")
		}
		if inside && act != nil && act.State == "active" && (act.QueryStart.Before(start) || act.QueryStart.After(end)) {
			incomplete("query_start does not match the sample's execution")
		}
		ambiguous := act != nil && act.WaitEventType == "Lock"
		for _, l := range p.Locks {
			if l.PID != s.Backend.PID {
				continue
			}
			if l.WaitStart == nil {
				ambiguous = true
				continue
			}
			ws := *l.WaitStart
			if ws.Before(start) {
				if inside {
					incomplete("lock wait started before the sample's execution")
				}
				continue
			}
			if ws.After(end) {
				continue
			}
			ambiguous = false
			key := l.Target + "@" + ws.Format(time.RFC3339Nano)
			e := eps[key]
			if e == nil {
				e = &episode{start: ws}
				eps[key] = e
				order = append(order, key)
			}
			e.last = i
			if len(l.Blockers) > 0 { // the holder may already be gone at the last poll of the wait
				e.blockers = l.Blockers
			}
			if act != nil && act.WaitEventType == "Lock" {
				e.event = act.WaitEvent
			} else if e.event == "" {
				e.event, _, _ = strings.Cut(l.Target, "/")
			}
		}
		if inside && !ambiguous {
			bounds = append(bounds, span{p.TBefore, p.TAfter})
		}
		// Only a poll that watched the backend, returned its row and is not ambiguous
		// can show that an episode is over (review of #284).
		settled[i] = watched && act != nil && !ambiguous
	}
	if end.Sub(prevBefore) > 3*interval {
		incomplete(fmt.Sprintf("poll gap %v over 3x the interval", end.Sub(prevBefore)))
	}
	bounds = append(bounds, span{end, end})
	for i := 1; i < len(bounds); i++ {
		r.Upper = max(r.Upper, bounds[i].after.Sub(bounds[i-1].before))
	}
	r.Lower = -1
	for _, key := range order {
		e := eps[key]
		stop := end
		for j := e.last + 1; j < len(polls) && polls[j].TBefore.Before(end); j++ {
			if settled[j] {
				stop = minTime(polls[j].TAfter, end)
				break
			}
		}
		upper := stop.Sub(e.start)
		lower := min(max(0, polls[e.last].TBefore.Sub(e.start)), upper)
		r.Upper, r.Cumulative = max(r.Upper, upper), r.Cumulative+lower
		if lower > r.Lower {
			r.Lower, r.WaitEvent, r.Blockers = lower, e.event, e.blockers
		}
	}
	r.Lower = max(r.Lower, 0)
	if !r.Complete {
		r.Upper = total
	}
	return r
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
