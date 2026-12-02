package proof

import (
	"fmt"
	"strings"
)

// Evaluation modes (spec 2026-12-01-lock-attributed-stalls). The writer
// chooses the mode; it is never inferred from the evidence present. An absent
// evaluation field is total_latency/v1, the rule every older proof was written
// under: stall budgets compare probe_stall_ms. Under lock_wait/v1 they judge
// probe_lock_wait_ms, the longest single heavyweight-lock wait of a probe
// sample, and total latency stays an observation.
const (
	EvalTotalLatencyV1 = "total_latency/v1"
	EvalLockWaitV1     = "lock_wait/v1"

	ObsProbeLockWait = "probe_lock_wait_ms" // per probe series; value repeats lower_bound_ms
	ObsLabNoise      = "lab_noise_ms"       // p99 warm-up probe latency, once per trial

	CoverageComplete   = "complete"
	CoverageIncomplete = "incomplete"
)

// evaluationMode returns the proof's mode; ok is false for an unknown one.
func evaluationMode(p Proof) (mode string, ok bool) {
	switch p.Evaluation {
	case "", EvalTotalLatencyV1:
		return EvalTotalLatencyV1, true
	case EvalLockWaitV1:
		return EvalLockWaitV1, true
	default:
		return p.Evaluation, false
	}
}

// stallSeriesType is the observation type a stall budget is judged on.
func stallSeriesType(mode string) string {
	if mode == EvalLockWaitV1 {
		return ObsProbeLockWait
	}
	return "probe_stall_ms"
}

// parseNum returns a non-negative JSON number.
func parseNum(n *Number) (decimal, bool) {
	if n == nil {
		return decimal{}, false
	}
	d, ok := n.parse()
	return d, ok && d.Sign() >= 0
}

// lockWaitShapeGaps checks a probe_lock_wait_ms observation without an error:
// usable bounds, upper not below lower, the value repeating lower_bound_ms
// and a known coverage. Any gap leaves its stall budget unobserved at best.
func lockWaitShapeGaps(o Observation) []string {
	if o.Type != ObsProbeLockWait || o.Error != "" {
		return nil
	}
	lo, okL := parseNum(o.LowerBoundMS)
	up, okU := parseNum(o.UpperBoundMS)
	_, okC := parseNum(o.CumulativeMS)
	var gaps []string
	switch {
	case !okL || !okU || !okC:
		gaps = append(gaps, fmt.Sprintf("lock-wait observation %s lacks usable lower_bound_ms, upper_bound_ms or cumulative_ms", o.ID))
	case up.Cmp(lo) < 0:
		gaps = append(gaps, fmt.Sprintf("lock-wait observation %s: upper_bound_ms %s is below lower_bound_ms %s", o.ID, o.UpperBoundMS, o.LowerBoundMS))
	}
	if v, ok := measure(o); ok && okL && v.Cmp(lo) != 0 {
		gaps = append(gaps, fmt.Sprintf("lock-wait observation %s: value %s is not its lower_bound_ms %s", o.ID, o.Value, o.LowerBoundMS))
	}
	if o.Coverage != CoverageComplete && o.Coverage != CoverageIncomplete {
		gaps = append(gaps, fmt.Sprintf("lock-wait observation %s has unknown coverage %q", o.ID, o.Coverage))
	}
	return gaps
}

// judgeLockWait judges one probe_lock_wait_ms observation against a budget.
// A lower bound over the budget is a proven break (red), whatever the
// coverage, error or upper bound. Otherwise the budget holds when the upper
// bound is within it: with incomplete coverage the writer sets the upper
// bound to the sample's total latency, which a lock wait never exceeds, so
// held is still proven (2026-12-02). An upper bound over the budget is amber,
// with the coverage reason when coverage was incomplete.
// name is how the observation is cited in reasons, e.g. "O-3 (not cited)".
func judgeLockWait(label, name string, o Observation, budgetMS int64) (red, amber []string) {
	budget := decimalOf(budgetMS)
	if lo, ok := parseNum(o.LowerBoundMS); ok && lo.Cmp(budget) > 0 {
		return []string{fmt.Sprintf("%s broken: %s lock wait ≥ %s ms (longest episode), budget %d ms", label, name, o.LowerBoundMS, budgetMS)}, nil
	}
	if o.Error != "" {
		return nil, nil // the failed observation is already reported for the whole proof
	}
	if gaps := lockWaitShapeGaps(o); len(gaps) > 0 {
		return nil, []string{fmt.Sprintf("%s unobserved: %s is not usable lock-wait evidence", label, name)}
	}
	up, _ := parseNum(o.UpperBoundMS)
	switch {
	case up.Cmp(budget) <= 0:
	case o.Coverage != CoverageComplete:
		amber = append(amber, fmt.Sprintf("%s unobserved: %s lock-sampler coverage is incomplete: %s; upper bound %s ms (total latency) is over budget %d ms",
			label, name, o.CoverageReason, o.UpperBoundMS, budgetMS))
	default:
		amber = append(amber, fmt.Sprintf("%s unobserved: %s lock wait between %s and %s ms straddles budget %d ms",
			label, name, o.LowerBoundMS, o.UpperBoundMS, budgetMS))
	}
	return nil, amber
}

// timedOut reports a timed-out total-latency sample under lock_wait/v1:
// elapsed statement time is never lock time, so without a proven lock wait
// the budget is unobserved (revised R-AC8).
func timedOut(label, name string, o Observation, budgetMS int64) []string {
	return []string{fmt.Sprintf("%s unobserved: %s timed out at ≥ %s ms; elapsed time is not lock time, and no lock wait over %d ms is proven",
		label, name, o.Value, budgetMS)}
}

// checkLockBudget is checkBudget under lock_wait/v1 over cited, usable
// evidence: the probe_lock_wait_ms observations of the kind's probe and the
// invariant's subject are judged; at least one must be cited.
func checkLockBudget(label string, inv Invariant, bk budgetKind, subject string, ev []Observation) (red, amber []string) {
	measured := 0
	for _, o := range ev {
		if (subject != "" && o.Subject != subject) || o.Probe != bk.probe {
			continue
		}
		switch o.Type {
		case ObsProbeLockWait:
			measured++
			r, a := judgeLockWait(label, o.ID, o, *inv.BudgetMS)
			red, amber = append(red, r...), append(amber, a...)
		case "probe_stall_ms":
			if o.LowerBound {
				amber = append(amber, timedOut(label, o.ID, o, *inv.BudgetMS)...)
			}
		}
	}
	if measured == 0 {
		amber = append(amber, label+" has no usable probe_lock_wait_ms measurement (evaluation lock_wait/v1)")
	}
	return red, amber
}

// uncitedLockGaps is uncitedBudgetGaps under lock_wait/v1: every lock-wait
// observation of the probe and subject that the invariant does not cite is
// judged too, a failed one (left out of the evidence) only for a proven
// break, and an uncited timed-out total-latency sample is a gap.
func uncitedLockGaps(label string, inv Invariant, bk budgetKind, subject string, obs map[string]Observation, all []Observation) (red, amber []string) {
	for _, o := range all {
		if o.Probe != bk.probe || (subject != "" && o.Subject != subject) {
			continue
		}
		cited := citedAndResolved(inv.Evidence, o, obs)
		name := o.ID
		if !cited {
			name += " (not cited)"
		}
		switch {
		case o.Type == ObsProbeLockWait && o.Error != "":
			r, _ := judgeLockWait(label, name, o, *inv.BudgetMS)
			red = append(red, r...)
		case cited:
		case o.Type == ObsProbeLockWait:
			if _, usable := measure(o); usable {
				r, a := judgeLockWait(label, name, o, *inv.BudgetMS)
				red, amber = append(red, r...), append(amber, a...)
			}
		case o.Type == "probe_stall_ms" && o.LowerBound && o.Error == "":
			amber = append(amber, timedOut(label, name, o, *inv.BudgetMS)...)
		}
	}
	return red, amber
}

// seriesWithoutLockWait lists, under lock_wait/v1, every probe series (a
// probe_stall_ms observation) of a trial that has no probe_lock_wait_ms of the
// same probe and subject in the same trial: lock-wait evidence of one trial
// never covers another (review of #287), so the budget is unobserved.
func seriesWithoutLockWait(p Proof) []string {
	byID := map[string]Observation{}
	for _, o := range p.Observations {
		byID[o.ID] = o
	}
	var out []string
	for _, t := range p.Trials {
		has := map[string]bool{}
		for _, id := range t.ObservationIDs {
			if o, ok := byID[id]; ok && o.Type == ObsProbeLockWait {
				has[string(o.Probe)+"|"+o.Subject] = true
			}
		}
		for _, id := range t.ObservationIDs {
			if o, ok := byID[id]; ok && o.Type == "probe_stall_ms" && !has[string(o.Probe)+"|"+o.Subject] {
				out = append(out, fmt.Sprintf("%s %s probe series %s has no probe_lock_wait_ms in its trial (%s): its stall budget is unobserved (evaluation lock_wait/v1)",
					o.Subject, o.Probe, o.ID, t.Clone))
			}
		}
	}
	return out
}

// StallWarnings lists, for a lock_wait/v1 proof, every required stall budget
// whose total probe latency is over the budget while no lock wait over it is
// proven: informational (the writer stores them in warnings), never a
// verdict change. A total_latency/v1 proof has none: there total latency is
// the budgeted measurement.
func StallWarnings(p Proof) []Warning {
	if mode, _ := evaluationMode(p); mode != EvalLockWaitV1 {
		return nil
	}
	var noise *Observation
	for i, o := range p.Observations {
		if v, ok := measure(o); ok && o.Type == ObsLabNoise {
			if noise == nil || v.Cmp(val(*noise)) > 0 {
				noise = &p.Observations[i]
			}
		}
	}
	var out []Warning
	for _, inv := range p.Invariants {
		kind, subject := SplitInvariantID(inv.ID)
		bk, ok := budgetKinds[kind]
		if !ok || inv.BudgetMS == nil || !inv.Required {
			continue
		}
		budget := decimalOf(*inv.BudgetMS)
		for _, o := range p.Observations {
			v, ok := measure(o)
			if !ok || o.Type != "probe_stall_ms" || o.LowerBound || o.Probe != bk.probe || o.Subject != subject || v.Cmp(budget) <= 0 {
				continue
			}
			ev, most := []string{o.ID}, ""
			var maxUp *decimal
			proven := false
			for _, l := range p.Observations {
				if l.Type != ObsProbeLockWait || l.Probe != bk.probe || l.Subject != subject {
					continue
				}
				ev = append(ev, l.ID)
				if lo, ok := parseNum(l.LowerBoundMS); ok && lo.Cmp(budget) > 0 {
					proven = true
				}
				if up, ok := parseNum(l.UpperBoundMS); ok && l.Error == "" && (maxUp == nil || up.Cmp(*maxUp) > 0) {
					maxUp, most = &up, fmt.Sprintf(" (lock wait at most %s ms)", l.UpperBoundMS)
				}
			}
			if proven {
				continue // the invariant is broken; the total is not the story
			}
			what := fmt.Sprintf("%s probe latency %s ms on %s is over the %d ms budget without a heavyweight-lock wait over it%s",
				bk.probe, o.Value, subject, *inv.BudgetMS, most)
			if noise != nil {
				what += fmt.Sprintf("; lab noise p99 %s ms", noise.Value)
				ev = append(ev, noise.ID)
			}
			out = append(out, Warning{What: what, Evidence: ev})
		}
	}
	return out
}

// unknownMode is the reason for a proof whose evaluation mode code does not know.
func unknownMode(mode string) string {
	return fmt.Sprintf("evaluation mode %q is unknown; stall budgets cannot be judged (known: %s)",
		mode, strings.Join([]string{EvalTotalLatencyV1, EvalLockWaitV1}, ", "))
}
