package proof

import (
	"fmt"
	"strings"
)

// isBudgetKind reports whether an invariant kind is a stall budget, which
// must carry budget_ms.
func isBudgetKind(kind string) bool { return strings.HasSuffix(kind, "_stall_budget") }

// predicate checks a non-budget invariant over its usable evidence for the
// invariant's subject. It never trusts the declared status.
type predicate func(id string, ev []Observation) (red, amber []string)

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

// zeroCount holds when every observation of typ is exactly 0 (and not a lower bound).
func zeroCount(typ string) predicate {
	return func(id string, ev []Observation) (red, amber []string) {
		m := ofType(ev, typ)
		if len(m) == 0 {
			return nil, []string{fmt.Sprintf("required invariant %s has no %s measurement", id, typ)}
		}
		for _, o := range m {
			switch {
			case *o.Value > 0:
				red = append(red, fmt.Sprintf("required invariant %s broken: %s %s = %g", id, o.ID, typ, *o.Value))
			case o.LowerBound:
				amber = append(amber, fmt.Sprintf("required invariant %s incomplete: %s is a lower bound", id, o.ID))
			}
		}
		return red, amber
	}
}

// rowsPreserved holds when every row_count_before equals every row_count_after.
func rowsPreserved(id string, ev []Observation) (red, amber []string) {
	before, after := ofType(ev, "row_count_before"), ofType(ev, "row_count_after")
	if len(before) == 0 || len(after) == 0 {
		return nil, []string{fmt.Sprintf("required invariant %s needs both row_count_before and row_count_after", id)}
	}
	for _, b := range before {
		for _, a := range after {
			switch {
			case b.LowerBound || a.LowerBound:
				amber = append(amber, fmt.Sprintf("required invariant %s incomplete: %s/%s is a lower bound", id, b.ID, a.ID))
			case *b.Value != *a.Value:
				red = append(red, fmt.Sprintf("required invariant %s broken: %s before %g, %s after %g", id, b.ID, *b.Value, a.ID, *a.Value))
			}
		}
	}
	return red, amber
}

func evaluateInvariant(inv Invariant, obs map[string]Observation) (red, amber []string) {
	switch inv.Status {
	case StatusBroken:
		red = append(red, fmt.Sprintf("required invariant %s is broken", inv.ID))
	case StatusUnobserved:
		amber = append(amber, fmt.Sprintf("required invariant %s is unobserved", inv.ID))
	case StatusHeld:
	default:
		amber = append(amber, fmt.Sprintf("required invariant %s has unknown status %q", inv.ID, inv.Status))
	}
	if len(inv.Evidence) == 0 {
		return red, append(amber, fmt.Sprintf("required invariant %s has no evidence", inv.ID))
	}
	var ev []Observation
	for _, id := range inv.Evidence {
		o, ok := obs[id]
		switch {
		case !ok:
			amber = append(amber, fmt.Sprintf("required invariant %s cites missing or ambiguous observation %s", inv.ID, id))
		case usable(o): // errors are reported per observation; a failed probe is never a short stall
			ev = append(ev, o)
		}
	}

	kind, subject := SplitInvariantID(inv.ID)
	pred, supported := predicates[kind]
	var r, a []string
	switch {
	case isBudgetKind(kind) && inv.BudgetMS == nil:
		a = []string{fmt.Sprintf("required invariant %s is a stall budget without budget_ms", inv.ID)}
	case inv.BudgetMS != nil:
		r, a = checkBudget(inv, ev)
	case supported:
		var own []Observation
		for _, o := range ev {
			if subject == "" || o.Subject == subject {
				own = append(own, o)
			}
		}
		r, a = pred(inv.ID, own)
	default:
		a = []string{fmt.Sprintf("required invariant %s: kind %q cannot be verified by code", inv.ID, kind)}
	}
	return append(red, r...), append(amber, a...)
}

// checkBudget compares applicable evidence against budget_ms. Inapplicable
// evidence is supplementary: allowed, never compared.
func checkBudget(inv Invariant, ev []Observation) (red, amber []string) {
	budget := float64(*inv.BudgetMS)
	measured := 0
	for _, o := range ev {
		if !applies(inv, o) {
			continue
		}
		measured++
		switch {
		case *o.Value > budget:
			bound := ""
			if o.LowerBound {
				bound = "at least "
			}
			red = append(red, fmt.Sprintf("required invariant %s broken: %s is %s%g ms, budget %d ms",
				inv.ID, o.ID, bound, *o.Value, *inv.BudgetMS))
		case o.LowerBound:
			amber = append(amber, fmt.Sprintf("required invariant %s incomplete: %s is a lower bound (%g ms) within budget %d ms",
				inv.ID, o.ID, *o.Value, *inv.BudgetMS))
		}
	}
	if measured == 0 {
		amber = append(amber, fmt.Sprintf("required invariant %s has no usable applicable measurement", inv.ID))
	}
	return red, amber
}
