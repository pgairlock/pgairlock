package atk005b

import (
	"fmt"
	"sort"
	"time"

	"github.com/pgairlock/pgairlock/pkg/engine/probe"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Window is the observed build window [Start, End] (spec attacks-core, ATK-005b).
type Window struct {
	Start, End time.Time
	Observed   bool
}

// Result is the decision with its numbers.
type Result struct {
	Status           proof.AttackStatus
	InWindow         []probe.Sample
	OutOfWindow      []probe.Sample
	InWindowMaxMS    float64
	OutOfWindowMaxMS float64
	SlotsInWindow    int
}

// timedOutSpan is the interval a timed-out sample stands for.
const timedOutSpan = 60 * time.Second

func stallMS(s probe.Sample) float64 {
	if s.LowerBound {
		return float64(timedOutSpan.Milliseconds())
	}
	return float64((s.StartedAt.Sub(s.ScheduledAt) + s.Duration).Microseconds()) / 1000
}

func finished(s probe.Sample) time.Time {
	if s.LowerBound {
		return s.ScheduledAt.Add(timedOutSpan)
	}
	return s.StartedAt.Add(s.Duration)
}

// Decide splits samples into in-window ([scheduled_at, finished_at] intersects
// the window; a timed-out sample spans 60 s) and out-of-window, and decides on
// in-window samples only:
//   - broke: any in-window stall over the budget (whether or not coverage is complete);
//   - inconclusive: no window, no slot scheduled inside it, or incomplete
//     coverage of the window (a hole longer than two intervals, or an in-window
//     probe error) without a stall over the budget;
//   - held: otherwise.
//
// Out-of-window samples are only reported.
func Decide(samples []probe.Sample, w Window, budgetMS int64, interval time.Duration) (Result, string) {
	var r Result
	sorted := append([]probe.Sample(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ScheduledAt.Before(sorted[j].ScheduledAt) })
	for _, s := range sorted {
		in := w.Observed && !s.ScheduledAt.After(w.End) && !finished(s).Before(w.Start)
		if in {
			r.InWindow = append(r.InWindow, s)
			r.InWindowMaxMS = max(r.InWindowMaxMS, stallMS(s))
			if !s.ScheduledAt.Before(w.Start) {
				r.SlotsInWindow++
			}
		} else {
			r.OutOfWindow = append(r.OutOfWindow, s)
			r.OutOfWindowMaxMS = max(r.OutOfWindowMaxMS, stallMS(s))
		}
	}
	budget := float64(budgetMS)
	switch {
	case r.InWindowMaxMS > budget:
		r.Status = proof.AttackBroke
		return r, fmt.Sprintf("an in-window write stall of %.0f ms exceeds the %d ms budget", r.InWindowMaxMS, budgetMS)
	case !w.Observed:
		r.Status = proof.AttackInconclusive
		return r, "no build window observed"
	case r.SlotsInWindow == 0:
		r.Status = proof.AttackInconclusive
		return r, fmt.Sprintf("no write slot scheduled inside the %.0f ms build window (table too small?)", float64(w.End.Sub(w.Start).Microseconds())/1000)
	}
	tol := probe.CoverageTolerance(interval, time.Duration(budgetMS)*time.Millisecond)
	if hole := coverageHole(r.InWindow, w, tol); hole != "" {
		r.Status = proof.AttackInconclusive
		return r, "incomplete_probe_coverage: " + hole
	}
	r.Status = proof.AttackHeld
	return r, fmt.Sprintf("%d in-window samples, max write stall %.0f ms within the %d ms budget", len(r.InWindow), r.InWindowMaxMS, budgetMS)
}

// coverageHole reports the first part of the window no in-window sample
// covers (allowing a hole up to tolerance, probe.CoverageTolerance), or an
// in-window probe error.
func coverageHole(in []probe.Sample, w Window, tolerance time.Duration) string {
	slack := tolerance
	covered := w.Start
	for _, s := range in {
		if s.Err != nil && !s.LowerBound {
			return fmt.Sprintf("probe error in the window: %v", s.Err)
		}
		if s.ScheduledAt.Sub(covered) > slack {
			return fmt.Sprintf("no sample between %s and %s", covered.Format(time.RFC3339Nano), s.ScheduledAt.Format(time.RFC3339Nano))
		}
		if f := finished(s); f.After(covered) {
			covered = f
		}
	}
	if w.End.Sub(covered) > slack {
		return fmt.Sprintf("no sample after %s", covered.Format(time.RFC3339Nano))
	}
	return ""
}

// runFacts is what the run observed besides the samples.
type runFacts struct {
	stopped            string // the run stopped before measuring (the reason), if not empty
	migrationCompleted bool
	sqlState           string // of the migration failure
}

// decideRun is the run's status: inconclusive when it stopped before
// measuring, and a held window becomes inconclusive when the migration failed
// on the attack clone; otherwise the window decision (r, why) stands.
func decideRun(f runFacts, r Result, why string) (proof.AttackStatus, string) {
	switch {
	case f.stopped != "":
		return proof.AttackInconclusive, f.stopped
	case !f.migrationCompleted && r.Status == proof.AttackHeld:
		return proof.AttackInconclusive, "the migration failed on the attack clone (" + f.sqlState + ")"
	}
	return r.Status, why
}
