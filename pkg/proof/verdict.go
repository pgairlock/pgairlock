package proof

import (
	"fmt"
	"strings"
)

// budgetKind says which measurement satisfies a known budget invariant kind.
type budgetKind struct {
	obsType string
	probe   Probe
}

// budgetKinds maps invariant kinds (the part of an invariant id before the
// first '.') to the observation that measures them. A budget invariant of an
// unlisted kind accepts any *_ms observation of its subject.
var budgetKinds = map[string]budgetKind{
	"read_stall_budget":  {obsType: "probe_stall_ms", probe: ProbeRead},
	"write_stall_budget": {obsType: "probe_stall_ms", probe: ProbeWrite},
}

// SplitInvariantID splits "<kind>.<subject>" at the first '.'; subject may be empty.
func SplitInvariantID(id string) (kind, subject string) {
	kind, subject, _ = strings.Cut(id, ".")
	return kind, subject
}

// ComputeVerdict derives the proof color from trials, observations, invariants
// and attacks. The stored Verdict field, not_checked and warnings are ignored.
func ComputeVerdict(p Proof) Verdict {
	v, _ := Evaluate(p)
	return v
}

// Evaluate returns the verdict and, for red or amber, the reasons for it.
// Red reasons are listed only when the proof is red, amber reasons only when
// it is amber. A green proof has no reasons. The rules are documented in
// schema/README.md ("Verdict rules").
func Evaluate(p Proof) (Verdict, []string) {
	var red, amber []string

	obs, dups := indexObservations(p.Observations)
	for _, id := range dups {
		amber = append(amber, fmt.Sprintf("observation id %s is not unique; its evidence is ambiguous", id))
	}
	for _, o := range p.Observations {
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

	byID := map[string]Invariant{}
	required := map[string]bool{}
	for _, inv := range p.Invariants {
		byID[inv.ID] = inv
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
			if _, declared := byID[atk.Invariant]; required[atk.Invariant] || !declared {
				red = append(red, fmt.Sprintf("attack %s broke %s", atk.ID, atk.Invariant))
			}
		case AttackInconclusive:
			amber = append(amber, fmt.Sprintf("attack %s is inconclusive", atk.ID))
		case AttackHeld:
			amber = append(amber, heldAttackGaps(atk, obs)...)
		default:
			amber = append(amber, fmt.Sprintf("attack %s has unknown status %q", atk.ID, atk.Status))
		}
	}

	for _, st := range p.Change.Statements {
		for _, req := range st.Requires {
			if isAttackID(req) {
				if !ran[req] {
					amber = append(amber, fmt.Sprintf("statement %d requires attack %s, which was not run", st.N, req))
				}
				continue
			}
			amber = append(amber, kindCoverageGaps(st, req, byID)...)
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

// indexObservations maps ids to observations. Ids that occur more than once
// are left out of the map (they are ambiguous) and returned in order of first
// repetition, so the outcome does not depend on their order.
func indexObservations(list []Observation) (map[string]Observation, []string) {
	count := map[string]int{}
	for _, o := range list {
		count[o.ID]++
	}
	obs := make(map[string]Observation, len(list))
	var dups []string
	for _, o := range list {
		switch count[o.ID] {
		case 1:
			obs[o.ID] = o
		default:
			if count[o.ID] > 0 {
				dups = append(dups, o.ID)
				count[o.ID] = 0 // report once
			}
		}
	}
	return obs, dups
}

func usable(o Observation) bool { return o.Error == "" && o.Value != nil }

// applies reports whether o measures the budget invariant inv.
func applies(inv Invariant, o Observation) bool {
	kind, subject := SplitInvariantID(inv.ID)
	if subject != "" && o.Subject != subject {
		return false
	}
	if k, ok := budgetKinds[kind]; ok {
		return o.Type == k.obsType && o.Probe == k.probe
	}
	return strings.HasSuffix(o.Type, "_ms")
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
	measured := 0
	for _, id := range inv.Evidence {
		o, ok := obs[id]
		if !ok {
			amber = append(amber, fmt.Sprintf("required invariant %s cites missing or ambiguous observation %s", inv.ID, id))
			continue
		}
		if !usable(o) {
			continue // reported as an observation error; a failed probe is never a short stall
		}
		if inv.BudgetMS == nil {
			measured++
			continue
		}
		if !applies(inv, o) {
			continue // supplementary evidence: allowed, never compared to the budget
		}
		measured++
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
	if measured == 0 {
		amber = append(amber, fmt.Sprintf("required invariant %s has no usable applicable measurement", inv.ID))
	}
	return red, amber
}

// heldAttackGaps: a held attack must cite at least one observation, and every
// cited observation must exist, be unique and carry no error.
func heldAttackGaps(atk Attack, obs map[string]Observation) []string {
	if len(atk.Evidence) == 0 {
		return []string{fmt.Sprintf("attack %s is held but cites no evidence", atk.ID)}
	}
	var gaps []string
	for _, id := range atk.Evidence {
		o, ok := obs[id]
		switch {
		case !ok:
			gaps = append(gaps, fmt.Sprintf("attack %s cites missing or ambiguous observation %s", atk.ID, id))
		case !usable(o):
			gaps = append(gaps, fmt.Sprintf("attack %s rests on failed observation %s", atk.ID, id))
		}
	}
	return gaps
}

// kindCoverageGaps: an invariant kind a statement requires must exist as a
// required invariant "<kind>.<subject>" for every subject the statement touches.
func kindCoverageGaps(st Statement, kind string, byID map[string]Invariant) []string {
	if len(st.Subjects) == 0 {
		return []string{fmt.Sprintf("statement %d requires %s but names no subject", st.N, kind)}
	}
	var gaps []string
	for _, s := range st.Subjects {
		id := kind + "." + s
		inv, ok := byID[id]
		switch {
		case !ok:
			gaps = append(gaps, fmt.Sprintf("statement %d requires %s, which was not checked", st.N, id))
		case !inv.Required:
			gaps = append(gaps, fmt.Sprintf("statement %d requires %s, but it is marked optional", st.N, id))
		}
	}
	return gaps
}

func isAttackID(s string) bool {
	return strings.HasPrefix(s, "ATK-") || strings.HasPrefix(s, "ADV-")
}
