package proof

import (
	"fmt"
	"slices"
	"strings"
)

// isBudgetKind reports whether an invariant kind is a stall budget, which
// must carry budget_ms.
func isBudgetKind(kind string) bool { return strings.HasSuffix(kind, "_stall_budget") }

// predicate checks a non-budget invariant over its usable evidence for the
// invariant's subject. It never trusts the declared status. label names the
// claim being checked in reasons, e.g. "required invariant rows_preserved.t".
type predicate func(label string, ev []Observation) (red, amber []string)

// predicates lists the non-budget kinds the code can verify. Any other
// non-budget kind is unverified (amber).
var predicates = map[string]predicate{
	"no_invalid_index":   zeroCount("invalid_indexes_after_repair"),
	"old_app_queries_ok": zeroCount("old_app_query_errors"),
	"rows_preserved":     rowsPreserved,
}

func ofType(ev []Observation, typ string) []Observation {
	var out []Observation
	for _, o := range ev {
		if o.Type == typ {
			out = append(out, o)
		}
	}
	return out
}

// val returns the value of an observation that collect already accepted.
func val(o Observation) decimal { d, _ := measure(o); return d }

// zeroCount holds when every observation of typ is exactly 0 (and not a lower bound).
func zeroCount(typ string) predicate {
	return func(label string, ev []Observation) (red, amber []string) {
		m := ofType(ev, typ)
		if len(m) == 0 {
			return nil, []string{fmt.Sprintf("%s has no %s measurement", label, typ)}
		}
		for _, o := range m {
			switch {
			case val(o).Sign() > 0:
				red = append(red, fmt.Sprintf("%s broken: %s %s = %s", label, o.ID, typ, o.Value))
			case o.LowerBound:
				amber = append(amber, fmt.Sprintf("%s incomplete: %s is a lower bound", label, o.ID))
			}
		}
		return red, amber
	}
}

// rowsPreserved holds when every row_count_before equals every row_count_after.
// A lower-bound count v stands for the interval [v, ∞): the pair is red when
// the intervals are disjoint (inequality is proven), amber while they overlap.
func rowsPreserved(label string, ev []Observation) (red, amber []string) {
	before, after := ofType(ev, "row_count_before"), ofType(ev, "row_count_after")
	if len(before) == 0 || len(after) == 0 {
		return nil, []string{fmt.Sprintf("%s needs both row_count_before and row_count_after", label)}
	}
	for _, b := range before {
		for _, a := range after {
			c := val(b).Cmp(val(a))
			disjoint := c != 0 && (!b.LowerBound || c > 0) && (!a.LowerBound || c < 0)
			switch {
			case disjoint:
				red = append(red, fmt.Sprintf("%s broken: %s before %s%s, %s after %s%s",
					label, b.ID, atLeast(b), b.Value, a.ID, atLeast(a), a.Value))
			case b.LowerBound || a.LowerBound:
				amber = append(amber, fmt.Sprintf("%s incomplete: %s/%s is a lower bound", label, b.ID, a.ID))
			}
		}
	}
	return red, amber
}

func atLeast(o Observation) string {
	if o.LowerBound {
		return "at least "
	}
	return ""
}

// collect resolves evidence ids to usable observations. A missing or
// ambiguous id, a failed observation, or a value that is not a finite,
// non-negative number is reported (amber) and left out.
func collect(label string, ids []string, obs map[string]Observation) (ev []Observation, amber []string) {
	for _, id := range ids {
		o, ok := obs[id]
		switch {
		case !ok:
			amber = append(amber, fmt.Sprintf("%s cites missing or ambiguous observation %s", label, id))
		case o.Error != "" || o.Value == nil:
			amber = append(amber, fmt.Sprintf("%s rests on failed observation %s", label, id))
		default:
			if _, usable := measure(o); !usable {
				amber = append(amber, fmt.Sprintf("%s rests on unusable value %s of observation %s", label, o.Value, id))
				continue
			}
			ev = append(ev, o)
		}
	}
	return ev, amber
}

// verify checks inv's kind over usable evidence. Dispatch is by kind only:
// budget_ms is read for stall-budget kinds and ignored for every other kind.
func verify(label string, inv Invariant, ev []Observation) (red, amber []string) {
	kind, subject := SplitInvariantID(inv.ID)
	if bk, ok := budgetKinds[kind]; ok {
		if inv.BudgetMS == nil {
			return nil, []string{fmt.Sprintf("%s is a stall budget without budget_ms", label)}
		}
		return checkBudget(label, inv, bk, subject, ev)
	}
	if isBudgetKind(kind) {
		return nil, []string{fmt.Sprintf("%s: stall budget kind %q has no probe in code (unverified)", label, kind)}
	}
	pred, ok := predicates[kind]
	if !ok {
		return nil, []string{fmt.Sprintf("%s: kind %q cannot be verified by code", label, kind)}
	}
	var own []Observation
	for _, o := range ev {
		if subject == "" || o.Subject == subject {
			own = append(own, o)
		}
	}
	return pred(label, own)
}

// evaluateInvariant checks a required invariant. all is every observation of
// the proof, in order and including ambiguous duplicates: a stall budget is
// also compared against applicable measurements the invariant does not cite,
// so leaving an unfavourable measurement out of the evidence cannot make it
// hold.
func evaluateInvariant(inv Invariant, obs map[string]Observation, all []Observation) (red, amber []string) {
	label := "required invariant " + inv.ID
	switch inv.Status {
	case StatusBroken:
		red = append(red, label+" is broken")
	case StatusUnobserved:
		amber = append(amber, label+" is unobserved")
	case StatusHeld:
	default:
		amber = append(amber, fmt.Sprintf("%s has unknown status %q", label, inv.Status))
	}
	if len(inv.Evidence) == 0 {
		return red, append(amber, label+" has no evidence")
	}
	ev, a := collect(label, inv.Evidence, obs)
	r2, a2 := verify(label, inv, ev)
	r3, a3 := uncitedBudgetGaps(label, inv, obs, all)
	return append(append(red, r2...), r3...), append(append(append(amber, a...), a2...), a3...)
}

// uncitedBudgetGaps compares every usable applicable measurement that inv
// does not cite, or cites by an ambiguous (duplicated) id, (probe_stall_ms of the kind's probe and inv's subject) with
// its budget: over budget is red, a lower bound within budget is amber.
func uncitedBudgetGaps(label string, inv Invariant, obs map[string]Observation, all []Observation) (red, amber []string) {
	kind, subject := SplitInvariantID(inv.ID)
	bk, ok := budgetKinds[kind]
	if !ok || inv.BudgetMS == nil {
		return nil, nil
	}
	budget := decimalOf(*inv.BudgetMS)
	for _, o := range all {
		if _, unique := obs[o.ID]; unique && slices.Contains(inv.Evidence, o.ID) {
			continue // cited and resolved to this observation: verify checked it
		}
		if o.Type != bk.obsType || o.Probe != bk.probe || (subject != "" && o.Subject != subject) || o.Error != "" || o.Value == nil {
			continue
		}
		d, usable := measure(o)
		if !usable {
			continue // reported as unusable for the whole proof
		}
		switch {
		case d.Cmp(budget) > 0:
			red = append(red, fmt.Sprintf("%s broken: %s (not cited) is %s%s ms, budget %d ms", label, o.ID, atLeast(o), o.Value, *inv.BudgetMS))
		case o.LowerBound:
			amber = append(amber, fmt.Sprintf("%s incomplete: %s (not cited) is a lower bound (%s ms) within budget %d ms",
				label, o.ID, o.Value, *inv.BudgetMS))
		}
	}
	return red, amber
}

// checkBudget compares applicable evidence (probe_stall_ms of the kind's probe
// and the invariant's subject) against budget_ms. Other evidence is
// supplementary: allowed, never compared.
func checkBudget(label string, inv Invariant, bk budgetKind, subject string, ev []Observation) (red, amber []string) {
	budget := decimalOf(*inv.BudgetMS)
	measured := 0
	for _, o := range ev {
		if (subject != "" && o.Subject != subject) || o.Type != bk.obsType || o.Probe != bk.probe {
			continue
		}
		measured++
		switch {
		case val(o).Cmp(budget) > 0:
			red = append(red, fmt.Sprintf("%s broken: %s is %s%s ms, budget %d ms",
				label, o.ID, atLeast(o), o.Value, *inv.BudgetMS))
		case o.LowerBound:
			amber = append(amber, fmt.Sprintf("%s incomplete: %s is a lower bound (%s ms) within budget %d ms",
				label, o.ID, o.Value, *inv.BudgetMS))
		}
	}
	if measured == 0 {
		amber = append(amber, label+" has no usable applicable measurement")
	}
	return red, amber
}
