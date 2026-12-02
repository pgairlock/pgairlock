package proof

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Observation types of a declared row_count_delta (values are never
// negative, so the sign is the type): rows_preserved expects
// after = before + added − removed.
const (
	ObsDeclaredRowsAdded   = "declared_rows_added"
	ObsDeclaredRowsRemoved = "declared_rows_removed"
)

// Observation types of ATK-004's data comparison: the pristine reference
// clone and the work clone after V then U. They are distinct from the
// correctness trial's table_checksum_before / table_checksum_after, so each
// comparison is judged only against its own counterpart (the two measure
// different column sets: the trial leaves declared column_changed columns
// out, the rollback compares every column present in both clones).
const (
	ObsRollbackChecksumReference = "rollback_checksum_reference"
	ObsRollbackChecksumRestored  = "rollback_checksum_restored"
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
	"no_invalid_index":   noInvalidIndex,
	"old_app_queries_ok": zeroCount("old_app_query_errors"),
	"rows_preserved":     rowsPreserved,
	"data_preserved":     dataPreserved,
	// ATK-004: the schema after V then U has no difference from the reference
	// within the comparison model, and every touched table's data is restored.
	"rollback_restores_schema": zeroCount("schema_diff_objects"),
	"rollback_restores_data":   checksumsEqual(ObsRollbackChecksumReference, ObsRollbackChecksumRestored),
	// Source facts of a script (script.go): declared and unreproduced facts are
	// never verified by the rehearsal; a known runner hang is broken.
	InvSourceDeclared:      unverifiedFact("declared by the user; the rehearsal does not verify it"),
	InvSourceUnreproduced:  unverifiedFact("the tool does this and the rehearsal does not reproduce it"),
	InvToolRunnerCompletes: runnerCompletes,
}

// dataPreserved holds when every table_checksum_before has the same sha as
// every table_checksum_after (the rehearsal spec's single checksum
// definition over the compared columns). A missing side is amber.
var dataPreserved = checksumsEqual("table_checksum_before", "table_checksum_after")

// checksumsEqual holds when every checksum of type beforeT has the same sha
// as every checksum of type afterT. A missing side is amber.
func checksumsEqual(beforeT, afterT string) predicate {
	return func(label string, ev []Observation) (red, amber []string) {
		return compareChecksums(label, ofType(ev, beforeT), ofType(ev, afterT), beforeT, afterT)
	}
}

func compareChecksums(label string, before, after []Observation, beforeT, afterT string) (red, amber []string) {
	if len(before) == 0 || len(after) == 0 {
		return nil, []string{fmt.Sprintf("%s needs both %s and %s", label, beforeT, afterT)}
	}
	for _, o := range append(slices.Clone(before), after...) {
		switch {
		case o.Error != "": // a failed checksum query is not a checksum, even with an equal sha
			return nil, []string{fmt.Sprintf("%s: checksum %s failed: %s", label, o.ID, o.Error)}
		case o.SHA == "":
			return nil, []string{fmt.Sprintf("%s: checksum %s has no sha", label, o.ID)}
		}
	}
	for _, b := range before {
		for _, a := range after {
			if b.SHA != a.SHA {
				red = append(red, fmt.Sprintf("%s broken: %s checksum before differs from %s after", label, b.ID, a.ID))
			}
		}
	}
	return red, nil
}

// predicateTypes lists the observation types each predicate reads: every
// observation of these types for the invariant's subject is applicable,
// whether or not the invariant cites it.
var predicateTypes = map[string][]string{
	"no_invalid_index":   {"invalid_indexes_after_repair", "invalid_indexes_after_rerun"},
	"old_app_queries_ok": {"old_app_query_errors"},
	"rows_preserved":     {"row_count_before", "row_count_after", ObsDeclaredRowsAdded, ObsDeclaredRowsRemoved},
	"data_preserved":     {"table_checksum_before", "table_checksum_after"},
	// Uncited rollback checksums of the subject count too, like data_preserved's.
	"rollback_restores_data": {ObsRollbackChecksumReference, ObsRollbackChecksumRestored},
	InvSourceDeclared:        {ObsSourceFact},
	InvSourceUnreproduced:    {ObsSourceFact},
	InvToolRunnerCompletes:   {ObsToolRunnerHang},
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

// noInvalidIndex holds when the repair left 0 invalid indexes (required) and
// every re-run of the file, when there is one (CREATE INDEX CONCURRENTLY IF NOT
// EXISTS, issue #140), left 0 invalid indexes too.
func noInvalidIndex(label string, ev []Observation) (red, amber []string) {
	red, amber = zeroCount("invalid_indexes_after_repair")(label, ev)
	if len(ofType(ev, "invalid_indexes_after_rerun")) > 0 {
		r, a := zeroCount("invalid_indexes_after_rerun")(label, ev)
		red, amber = append(red, r...), append(amber, a...)
	}
	return red, amber
}

// rowsPreserved holds when every row_count_before equals every row_count_after.
// A lower-bound count v stands for the interval [v, ∞): the pair is red when
// the intervals are disjoint (inequality is proven), amber while they overlap.
func rowsPreserved(label string, ev []Observation) (red, amber []string) {
	before, after := ofType(ev, "row_count_before"), ofType(ev, "row_count_after")
	if len(before) == 0 || len(after) == 0 {
		return nil, []string{fmt.Sprintf("%s needs both row_count_before and row_count_after", label)}
	}
	if decl := append(ofType(ev, ObsDeclaredRowsAdded), ofType(ev, ObsDeclaredRowsRemoved)...); len(decl) > 0 {
		return rowsWithDelta(label, before, after, decl)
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

// rowsWithDelta checks after = before + declared delta exactly. More than one
// declaration, a lower-bound count or a value too large to add is amber.
func rowsWithDelta(label string, before, after, decl []Observation) (red, amber []string) {
	if len(decl) > 1 {
		return nil, []string{fmt.Sprintf("%s: more than one declared row count delta", label)}
	}
	delta, ok := val(decl[0]).integer()
	if !ok {
		return nil, []string{fmt.Sprintf("%s: declared delta %s is not a usable integer", label, decl[0].ID)}
	}
	if decl[0].Type == ObsDeclaredRowsRemoved {
		delta.Neg(delta)
	}
	for _, b := range before {
		for _, a := range after {
			bi, ok1 := val(b).integer()
			ai, ok2 := val(a).integer()
			switch {
			case b.LowerBound || a.LowerBound || decl[0].LowerBound || !ok1 || !ok2:
				amber = append(amber, fmt.Sprintf("%s incomplete: %s/%s cannot be compared with declared delta %s", label, b.ID, a.ID, decl[0].ID))
			case new(big.Int).Add(bi, delta).Cmp(ai) != 0:
				red = append(red, fmt.Sprintf("%s broken: %s before %s plus declared delta %s (%s) is not %s after %s",
					label, b.ID, b.Value, decl[0].ID, delta, a.ID, a.Value))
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
func verify(mode, label string, inv Invariant, ev []Observation) (red, amber []string) {
	kind, subject := SplitInvariantID(inv.ID)
	if bk, ok := budgetKinds[kind]; ok {
		if inv.BudgetMS == nil {
			return nil, []string{fmt.Sprintf("%s is a stall budget without budget_ms", label)}
		}
		switch mode {
		case EvalTotalLatencyV1:
			return checkBudget(label, inv, bk, subject, ev)
		case EvalLockWaitV1:
			return checkLockBudget(label, inv, bk, subject, ev)
		default:
			return nil, []string{fmt.Sprintf("%s: %s", label, unknownMode(mode))}
		}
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
// the proof, in order and including ambiguous duplicates: the invariant is
// also checked against every applicable measurement it does not cite (stall
// budgets and predicates alike), so leaving an unfavourable measurement out
// of the evidence, or citing none, cannot make it hold.
func evaluateInvariant(mode string, inv Invariant, obs map[string]Observation, all []Observation) (red, amber []string) {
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
	var ev []Observation
	if len(inv.Evidence) == 0 {
		amber = append(amber, label+" has no evidence")
	} else {
		var a []string
		ev, a = collect(label, inv.Evidence, obs)
		amber = append(amber, a...)
	}
	r2, a2 := verifyWithUncited(mode, label, inv, ev, uncitedPredicateObs(inv, obs, all))
	r3, a3 := uncitedBudgetGaps(mode, label, inv, obs, all)
	return append(append(red, r2...), r3...), append(append(amber, a2...), a3...)
}

// verifyWithUncited runs verify on the cited evidence (which must measure the
// invariant: wrong or missing evidence stays amber), then again with the
// uncited applicable observations added. Uncited observations can only add
// findings (a contradiction, a lower bound); they never stand in for evidence
// the invariant failed to cite.
func verifyWithUncited(mode, label string, inv Invariant, ev, uncited []Observation) (red, amber []string) {
	red, amber = verify(mode, label, inv, ev)
	if len(uncited) == 0 {
		return red, amber
	}
	r, a := verify(mode, label, inv, append(slices.Clone(ev), uncited...))
	return union(red, r), union(amber, a)
}

// union appends the strings of b that a does not hold, keeping order.
func union(a, b []string) []string {
	for _, s := range b {
		if !slices.Contains(a, s) {
			a = append(a, s)
		}
	}
	return a
}

// citedAndResolved reports whether o is evidence inv cites and that resolved
// uniquely (verify already has it). An observation cited by an ambiguous,
// duplicated id is not resolved, so every copy of it is still checked.
func citedAndResolved(evidence []string, o Observation, obs map[string]Observation) bool {
	_, unique := obs[o.ID]
	return unique && slices.Contains(evidence, o.ID)
}

// uncitedPredicateObs returns the usable observations a predicate kind reads
// (its types, the invariant's subject) that the evidence does not cite or
// cites only by an ambiguous id.
func uncitedPredicateObs(inv Invariant, obs map[string]Observation, all []Observation) []Observation {
	kind, subject := SplitInvariantID(inv.ID)
	types, ok := predicateTypes[kind]
	if !ok {
		return nil
	}
	var out []Observation
	for _, o := range all {
		if citedAndResolved(inv.Evidence, o, obs) || !slices.Contains(types, o.Type) || (subject != "" && o.Subject != subject) {
			continue
		}
		if o.Error != "" || o.Value == nil {
			continue // reported for the whole proof
		}
		if _, usable := measure(o); usable {
			out = append(out, o)
		}
	}
	return out
}

// uncitedBudgetGaps compares every usable applicable measurement
// (probe_stall_ms of the kind's probe and inv's subject) that inv does not
// cite, or cites only by an ambiguous id, with its budget: over budget is red,
// a lower bound within budget is amber.
func uncitedBudgetGaps(mode, label string, inv Invariant, obs map[string]Observation, all []Observation) (red, amber []string) {
	kind, subject := SplitInvariantID(inv.ID)
	bk, ok := budgetKinds[kind]
	if !ok || inv.BudgetMS == nil {
		return nil, nil
	}
	switch mode {
	case EvalLockWaitV1:
		return uncitedLockGaps(label, inv, bk, subject, obs, all)
	case EvalTotalLatencyV1:
	default:
		return nil, nil // verify reports the unknown mode
	}
	budget := decimalOf(*inv.BudgetMS)
	for _, o := range all {
		if citedAndResolved(inv.Evidence, o, obs) {
			continue // verify checked it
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
