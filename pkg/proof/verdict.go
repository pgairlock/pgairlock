package proof

import (
	"fmt"
	"slices"
	"strings"
)

// budgetKind says which measurement satisfies a known budget invariant kind.
type budgetKind struct {
	obsType string
	probe   Probe
}

// budgetKinds maps stall-budget invariant kinds (the part of an invariant id
// before the first '.') to the observation that measures them. A
// *_stall_budget kind not listed here cannot be verified (amber).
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
		for _, id := range t.ObservationIDs {
			if _, ok := obs[id]; !ok {
				amber = append(amber, fmt.Sprintf("trial %d cites missing or ambiguous observation %s", i+1, id))
			}
		}
	}

	// Repeated invariant ids are ambiguous: each copy is still evaluated on
	// its own, but none of them is used for lookups (coverage, attacks).
	invCount := map[string]int{}
	for _, inv := range p.Invariants {
		invCount[inv.ID]++
	}
	byID := map[string]Invariant{}
	required := map[string]bool{}
	for _, inv := range p.Invariants {
		switch invCount[inv.ID] {
		case 1:
			byID[inv.ID] = inv
		case -1: // already reported
		default:
			amber = append(amber, fmt.Sprintf("invariant id %s is not unique; it is ambiguous", inv.ID))
			invCount[inv.ID] = -1
		}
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
			r, a := heldAttackGaps(atk, byID, obs)
			red = append(red, r...)
			amber = append(amber, a...)
		default:
			amber = append(amber, fmt.Sprintf("attack %s has unknown status %q", atk.ID, atk.Status))
		}
	}

	// files collects every file of a name: a repeated name is ambiguous, and
	// is red when any same-named file is transactional for a concurrent build.
	files := map[string][]ChangeFile{}
	for _, f := range p.Change.Files {
		files[f.Name] = append(files[f.Name], f)
	}
	for name, fs := range files {
		if len(fs) > 1 {
			amber = append(amber, fmt.Sprintf("file name %s is not unique; statements naming it are ambiguous", name))
		}
	}
	for _, st := range p.Change.Statements {
		fs := files[st.File]
		tx := slices.ContainsFunc(fs, func(f ChangeFile) bool { return f.Transactional })
		switch {
		case st.File == "":
			amber = append(amber, fmt.Sprintf("statement %d names no file", st.N))
		case len(fs) == 0:
			amber = append(amber, fmt.Sprintf("statement %d names unknown file %s", st.N, st.File))
		case tx && st.Operation == "create_index_concurrently":
			red = append(red, fmt.Sprintf("statement %d: CREATE INDEX CONCURRENTLY cannot run inside transactional file %s", st.N, st.File))
		}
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

// heldAttackGaps: a held attack must cite evidence, and that evidence must
// satisfy the invariant the attack names, checked by kind with the declared
// invariant's budget when it is declared. A contradiction is red, unusable or
// unrelated evidence is amber. For an invariant declared optional, a
// contradiction is only amber (optional invariants never make a proof red).
func heldAttackGaps(atk Attack, byID map[string]Invariant, obs map[string]Observation) (red, amber []string) {
	if len(atk.Evidence) == 0 {
		return nil, []string{fmt.Sprintf("attack %s is held but cites no evidence", atk.ID)}
	}
	label := fmt.Sprintf("attack %s (held, %s)", atk.ID, atk.Invariant)
	check := Invariant{ID: atk.Invariant, Required: true, Status: StatusHeld, Evidence: atk.Evidence}
	declared, ok := byID[atk.Invariant]
	if ok {
		check.BudgetMS = declared.BudgetMS
	}
	ev, amber := collect(label, atk.Evidence, obs)
	r, a := verify(label, check, ev)
	amber = append(amber, a...)
	if ok && !declared.Required {
		return nil, append(amber, r...)
	}
	return r, amber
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
