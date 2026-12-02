package attack

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Lock-wait evidence of probe series (spec 2026-12-01-lock-attributed-stalls,
// evaluation lock_wait/v1): stall budgets are judged on the longest single
// heavyweight-lock wait of a judged probe sample; total latency stays the
// probe_stall_ms observation.

// LockPolls is what one lock sampler collected for one probe runner.
type LockPolls struct {
	Polls    []probe.Poll
	Interval time.Duration // the sampler's configured poll interval
	Err      error         // the sampler failed to start or was dropped
}

// LockSampler samples the heavyweight-lock waits of one probe runner's backends.
type LockSampler struct {
	s   *probe.Sampler
	err error
}

// StartLockSampler starts polling r's live backends on its own connection
// built from admin (a role that sees every backend's wait events: the lab
// admin, connected to any database of the clone's server). Start it before
// the first probe sample the window judges and stop it after the runner has
// stopped (every in-flight sample finished). A failure to start is not fatal:
// it becomes the error of every lock-wait observation of the window.
func StartLockSampler(ctx context.Context, admin *pgx.ConnConfig, r *probe.Runner) *LockSampler {
	if admin == nil {
		return &LockSampler{err: errors.New("lock sampler: no admin connection to the clone's server")}
	}
	s, err := probe.StartLockSampler(ctx, admin, r.Backends, probe.DefaultLockPollInterval)
	return &LockSampler{s: s, err: err}
}

// Stop ends sampling and returns the polls and the sampler error, if any.
func (l *LockSampler) Stop() LockPolls {
	lp := LockPolls{Interval: probe.DefaultLockPollInterval, Err: l.err}
	if l.s != nil {
		lp.Polls, lp.Err = l.s.Stop()
	}
	return lp
}

func msNum(d time.Duration) *proof.Number { return num(float64(d.Microseconds()) / 1000) }

// LockWaitObservation maps a series' lock-wait estimate to its
// probe_lock_wait_ms observation. The value repeats lower_bound_ms. A
// sampler failure is the observation's error (value null, never a zero
// wait); its proven lower bound, if any, is kept with the wait event and
// blockers of that episode, so a break survives the failure (L-AC3c), and
// nothing else is claimed (no upper bound, coverage or poll interval).
func LockWaitObservation(s probe.Series, lw probe.LockWait) proof.Observation {
	at := time.Now()
	if len(s.Samples) > 0 {
		at = s.Samples[0].StartedAt
		longest := time.Duration(-1)
		for i, r := range lw.Samples {
			if i < len(s.Samples) && r.Lower > longest {
				longest, at = r.Lower, s.Samples[i].StartedAt
			}
		}
	}
	o := proof.Observation{Type: proof.ObsProbeLockWait, Probe: proof.Probe(s.Target.Kind), Subject: s.Target.Table,
		ScheduledAt: Ts(at), StartedAt: Ts(at),
		SHA: SHA([]any{s.Samples, lw.Lower, lw.Upper, lw.Cumulative, lw.Complete, lw.Reason, lw.WaitEvent, lw.Blockers, lw.PollMedian, lw.PollMax})}
	if lw.Lower > 0 {
		o.WaitEvent = lw.WaitEvent
		for _, b := range lw.Blockers {
			o.Blockers = append(o.Blockers, int64(b))
		}
	}
	if lw.SamplerErr != nil {
		o.Error = lw.SamplerErr.Error()
		if lw.Lower > 0 {
			o.LowerBoundMS = msNum(lw.Lower)
		}
		return o
	}
	o.Value, o.LowerBoundMS, o.UpperBoundMS, o.CumulativeMS = msNum(lw.Lower), msNum(lw.Lower), msNum(lw.Upper), msNum(lw.Cumulative)
	o.PollMS = &proof.PollMS{Median: *msNum(lw.PollMedian), Max: *msNum(lw.PollMax)}
	o.Coverage = proof.CoverageComplete
	if !lw.Complete {
		o.Coverage, o.CoverageReason = proof.CoverageIncomplete, lw.Reason
		if o.CoverageReason == "" {
			o.CoverageReason = "coverage incomplete"
		}
	}
	return o
}

// RecordLockWait records the probe_lock_wait_ms of one series over exactly
// its samples (the judged ones) and judges it against budget.
//
// The upper bound written (and judged) is at least the latency of every
// incompletely covered sample: a reader may hold the budget on it, because a
// lock wait never exceeds its sample's latency.
func RecordLockWait(add func(proof.Observation) string, s probe.Series, lp LockPolls, budget time.Duration) (string, probe.LockWait, probe.LockVerdict) {
	lw := probe.EstimateLockWait(s.Samples, lp.Polls, lp.Interval, lp.Err)
	// Only an incomplete sample falls back to its latency; a completely covered
	// one keeps its proven bound (review of #288).
	for i, r := range lw.Samples {
		if !r.Complete && i < len(s.Samples) {
			lw.Upper = max(lw.Upper, s.Samples[i].Duration)
		}
	}
	return add(LockWaitObservation(s, lw)), lw, probe.Judge(lw, budget)
}

// withLockWait adds the lock-wait evidence of the judged series to ids.
func withLockWait(ids ProbeIDs, add func(proof.Observation) string, judged probe.Series, lp LockPolls, budget time.Duration) ProbeIDs {
	var lw probe.LockWait
	ids.LockWait, lw, ids.Lock = RecordLockWait(add, judged, lp, budget)
	ids.LockLowerMS = float64(lw.Lower.Microseconds()) / 1000
	return ids
}

// RecordProbeLocks is RecordProbeIn with the series' lock-wait evidence: the
// probe_lock_wait_ms is built over exactly the samples RecordProbeIn judges
// (the window widened by tolerance, plus any errored or timed-out sample).
func RecordProbeLocks(add func(proof.Observation) string, s probe.Series, interval, tolerance, budget time.Duration, start, end time.Time, lp LockPolls) ProbeIDs {
	ids := RecordProbeIn(add, s, interval, tolerance, start, end)
	return withLockWait(ids, add, judgedIn(s, tolerance, start, end), lp, budget)
}

// RecordProbeAndLocks is RecordProbe with the lock-wait evidence of the same samples.
func RecordProbeAndLocks(add func(proof.Observation) string, s probe.Series, interval, budget time.Duration, lp LockPolls) ProbeIDs {
	return withLockWait(RecordProbe(add, s, interval), add, s, lp, budget)
}

// LockStatus is the stall invariant's status under lock_wait/v1: broken on a
// proven lock wait over the budget; held only when the lock wait is held and
// the series has no probe error, gap or timeout; unobserved otherwise.
func (p ProbeIDs) LockStatus() proof.InvariantStatus {
	switch {
	case p.Lock == probe.LockBroken:
		return proof.StatusBroken
	case p.Lock == probe.LockHeld && p.Errors == 0 && p.Gaps == 0 && !p.Lower:
		return proof.StatusHeld
	default:
		return proof.StatusUnobserved
	}
}
