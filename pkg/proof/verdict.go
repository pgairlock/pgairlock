package proof

import (
	"fmt"
	"strings"
)

// ComputeVerdict derives the proof color from trials, observations, invariants
// and attacks. The stored Verdict field, not_checked and warnings are ignored.
func ComputeVerdict(p Proof) Verdict {
	v, _ := Evaluate(p)
	return v
}

// Evaluate returns the verdict and, for red or amber, the reasons for it.
// Reasons for red are listed only when the proof is red; amber reasons only
// when it is amber. A green proof has no reasons.
//
// Red: a trial's migration did not complete; a required invariant is broken,
// either by its stated status or because an evidence observation of a
// duration type (*_ms) exceeds its budget (a lower-bound value counts only if
// it already exceeds the budget); or an attack broke a required invariant or
// one the proof does not declare.
//
// Amber: no trials; no required invariant; a required invariant is
// unobserved, has no evidence, cites a missing observation, rests on a
// lower-bound value within budget; any observation carries an error; an
// attack is inconclusive; an attack a statement requires was not run.
func Evaluate(p Proof) (Verdict, []string) {
	var red, amber []string

	obs := make(map[string]Observation, len(p.Observations))
	for _, o := range p.Observations {
		obs[o.ID] = o
		if o.Error != "" {
			amber = append(amber, fmt.Sprintf("observation %s has an error: %s", o.ID, o.Error))
		}
	}

	if len(p.Trials) == 0 {
		amber = append(amber, "no trials were run")
	}
	for i, t := range p.Trials {
		if !t.MigrationCompleted {
			msg := fmt.Sprintf("migration did not complete in trial %d (%s)", i+1, t.Kind)
			if t.MigrationError != "" {
				msg += ": " + t.MigrationError
			}
			red = append(red, msg)
		}
	}

	required := map[string]bool{}
	declared := map[string]bool{}
	for _, inv := range p.Invariants {
		declared[inv.ID] = true
		if !inv.Required {
			continue
		}
		required[inv.ID] = true
		r, a := evaluateInvariant(inv, obs)
		red = append(red, r...)
		amber = append(amber, a...)
	}
	if len(required) == 0 {
		amber = append(amber, "no required invariant was checked")
	}

	ran := map[string]bool{}
	for _, atk := range p.Attacks {
		ran[atk.ID] = true
		switch atk.Status {
		case AttackBroke:
			if required[atk.Invariant] || !declared[atk.Invariant] {
				red = append(red, fmt.Sprintf("attack %s broke %s", atk.ID, atk.Invariant))
			}
		case AttackInconclusive:
			amber = append(amber, fmt.Sprintf("attack %s is inconclusive", atk.ID))
		case AttackHeld:
		default:
			amber = append(amber, fmt.Sprintf("attack %s has unknown status %q", atk.ID, atk.Status))
		}
	}
	for _, st := range p.Change.Statements {
		for _, req := range st.Requires {
			if isAttackID(req) && !ran[req] {
				amber = append(amber, fmt.Sprintf("statement %d requires attack %s, which was not run", st.N, req))
			}
		}
	}

	switch {
	case len(red) > 0:
		return VerdictRed, red
	case len(amber) > 0:
		return VerdictAmber, amber
	default:
		return VerdictGreen, nil
	}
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
		amber = append(amber, fmt.Sprintf("required invariant %s has no evidence", inv.ID))
	}
	for _, id := range inv.Evidence {
		o, ok := obs[id]
		if !ok {
			amber = append(amber, fmt.Sprintf("required invariant %s cites missing observation %s", inv.ID, id))
			continue
		}
		if o.Error != "" || o.Value == nil {
			// Already reported as an observation error; a failed probe is never a short stall.
			if o.Error == "" {
				amber = append(amber, fmt.Sprintf("observation %s for %s has no value", id, inv.ID))
			}
			continue
		}
		if inv.BudgetMS == nil || !strings.HasSuffix(o.Type, "_ms") {
			continue
		}
		budget := float64(*inv.BudgetMS)
		switch {
		case *o.Value > budget:
			bound := ""
			if o.LowerBound {
				bound = "at least "
			}
			red = append(red, fmt.Sprintf("required invariant %s broken: %s is %s%g ms, budget %d ms",
				inv.ID, id, bound, *o.Value, *inv.BudgetMS))
		case o.LowerBound:
			amber = append(amber, fmt.Sprintf("required invariant %s incomplete: %s is a lower bound (%g ms) within budget %d ms",
				inv.ID, id, *o.Value, *inv.BudgetMS))
		}
	}
	return red, amber
}

func isAttackID(s string) bool {
	return strings.HasPrefix(s, "ATK-") || strings.HasPrefix(s, "ADV-")
}
