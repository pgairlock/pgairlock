package proof

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// budgetKind says which measurement satisfies a known budget invariant kind.
type budgetKind struct {
	obsType string
	probe   Probe
}

// budgetKinds maps stall-budget invariant kinds (the part of an invariant id
// before the first '.') to the observation that measures them under
// total_latency/v1 and their probe; lock_wait/v1 judges probe_lock_wait_ms of
// the same probe instead (lockwait.go). A *_stall_budget kind not listed here
// cannot be verified (amber).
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

// Evaluate returns the verdict and, for red or amber, the reasons for it. A
// red proof lists its red reasons first, then its amber gaps (both matter to
// the reader: a self-reported break with missing evidence is red and its gaps
// are reported). An amber proof lists its amber reasons. A green proof has no
// reasons. The rules are documented in
// schema/README.md ("Verdict rules").
func Evaluate(p Proof) (Verdict, []string) {
	var red, amber []string

	mode, known := evaluationMode(p)
	if !known {
		amber = append(amber, unknownMode(mode))
	}
	obs, dups := indexObservations(p.Observations)
	for _, id := range dups {
		amber = append(amber, fmt.Sprintf("observation id %s is not unique; its evidence is ambiguous", id))
	}
	// Every observation in the proof must be usable, cited or not: a failed
	// probe, a missing value, or a value that is negative or not a JSON number
	// is never read as a short stall or a zero count.
	for _, o := range p.Observations {
		switch _, ok := measure(o); {
		case o.Error != "":
			amber = append(amber, fmt.Sprintf("observation %s has an error: %s", o.ID, o.Error))
		case o.Value == nil:
			amber = append(amber, fmt.Sprintf("observation %s has no value and no error", o.ID))
		case !ok:
			amber = append(amber, fmt.Sprintf("observation %s has unusable value %s (negative or not a JSON number)", o.ID, o.Value))
		}
		if mode == EvalLockWaitV1 {
			amber = append(amber, lockWaitShapeGaps(o)...)
		}
	}

	if len(p.Trials) == 0 {
		amber = append(amber, "no trials were run")
	}
	for i, t := range p.Trials {
		if t.MigrationCompleted && t.MigrationError != "" {
			red = append(red, fmt.Sprintf("trial %d (%s) claims the migration completed but reports migration_error: %s",
				i+1, t.Kind, t.MigrationError))
		}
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
		r, a := migrationOutcome(i, t, obs)
		red = append(red, r...)
		amber = append(amber, a...)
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
		r, a := evaluateInvariant(mode, inv, obs, p.Observations)
		red = append(red, r...)
		amber = append(amber, a...)
	}
	if len(required) == 0 {
		amber = append(amber, "no required invariant was checked")
	}
	if mode == EvalLockWaitV1 {
		amber = append(amber, seriesWithoutLockWait(p)...)
	}

	// requiredAttacks are the attacks some statement requires. A required
	// attack that broke is a failed requirement, whatever the optional flag
	// of the invariant it names.
	requiredAttacks := map[string]bool{}
	for _, st := range p.Change.Statements {
		for _, req := range st.Requires {
			if isAttackID(req) {
				requiredAttacks[req] = true
			}
		}
	}

	ran := map[string]bool{}
	for _, atk := range p.Attacks {
		ran[atk.ID] = true
		switch atk.Status {
		case AttackBroke:
			// The evidence is checked on every path; a self-reported break is
			// never downgraded below red when it matters (fail closed), and is
			// never green.
			_, declared := byID[atk.Invariant]
			if requiredAttacks[atk.ID] || required[atk.Invariant] || !declared {
				red = append(red, fmt.Sprintf("attack %s broke %s", atk.ID, atk.Invariant))
			}
			amber = append(amber, brokeAttackFindings(mode, atk, byID, obs)...)
		case AttackInconclusive:
			amber = append(amber, fmt.Sprintf("attack %s is inconclusive", atk.ID))
		case AttackHeld:
			r, a := heldAttackGaps(mode, atk, byID, obs, p.Observations, requiredAttacks[atk.ID])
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
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if len(files[name]) > 1 {
			amber = append(amber, fmt.Sprintf("file name %s is not unique; statements naming it are ambiguous", name))
		}
	}
	// A script (v2) has no files: each statement is judged on the segment and
	// batch it runs in, and every source fact must be covered by an invariant.
	script := p.Change.Source != nil || p.Schema == SchemaProofV2
	places := scriptPlaces(p.Change.Segments)
	if script {
		if p.Change.Source == nil {
			amber = append(amber, "the proof of a script has no source")
		}
		amber = append(amber, factGaps(p.Change.Source, byID)...)
	}
	for _, st := range p.Change.Statements {
		var r, a []string
		if script {
			r, a = scriptStatementGaps(st, places)
		} else {
			fs := files[st.File]
			switch {
			case st.File == "":
				amber = append(amber, fmt.Sprintf("statement %d names no file", st.N))
			case len(fs) == 0:
				amber = append(amber, fmt.Sprintf("statement %d names unknown file %s", st.N, st.File))
			}
			tx := slices.ContainsFunc(fs, func(f ChangeFile) bool { return f.Transactional })
			r, a = concurrentGaps(st, tx, "transactional file "+st.File)
		}
		red = append(red, r...)
		amber = append(amber, a...)
		amber = append(amber, lockCoverageGaps(mode, st, byID, p.Observations)...)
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
		return VerdictRed, append(red, amber...)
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

// heldAttackGaps: a held attack must cite evidence, and that evidence, plus
// every applicable observation it does not cite, must satisfy the invariant
// the attack names, checked by kind with the declared
// invariant's budget when it is declared. A contradiction is red, unusable or
// unrelated evidence is amber. For an invariant declared optional, a
// contradiction is only amber, unless a statement requires the attack.
func heldAttackGaps(mode string, atk Attack, byID map[string]Invariant, obs map[string]Observation, all []Observation, requiredAttack bool) (red, amber []string) {
	label := fmt.Sprintf("attack %s (held, %s)", atk.ID, atk.Invariant)
	var noEvidence []string
	if len(atk.Evidence) == 0 {
		// Still checked against the applicable measurements below: a recorded
		// contradiction is red even without cited evidence.
		noEvidence = []string{fmt.Sprintf("attack %s is held but cites no evidence", atk.ID)}
	}
	check := Invariant{ID: atk.Invariant, Required: true, Status: StatusHeld, Evidence: atk.Evidence}
	declared, ok := byID[atk.Invariant]
	if ok {
		check.BudgetMS = declared.BudgetMS
	}
	ev, amber := collect(label, atk.Evidence, obs)
	amber = append(noEvidence, amber...)
	// Like an invariant, a held attack is checked against every applicable
	// measurement, cited or not.
	r, a := verifyWithUncited(mode, label, check, ev, uncitedPredicateObs(check, obs, all))
	amber = append(amber, a...)
	r2, a2 := uncitedBudgetGaps(mode, label, check, obs, all)
	r, amber = append(r, r2...), append(amber, a2...)
	if ok && !declared.Required && !requiredAttack {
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

// concurrentForm describes a *_concurrently operation: the lock it takes
// and whether PostgreSQL refuses to run it inside a transaction block.
type concurrentForm struct {
	lock      string
	noTxBlock bool
}

// concurrentForms lists the known concurrent operations with the strongest
// lock each takes. REFRESH MATERIALIZED VIEW CONCURRENTLY may run inside a
// transaction block and takes EXCLUSIVE. DETACH PARTITION ... CONCURRENTLY
// takes ACCESS EXCLUSIVE on the partition (SHARE UPDATE EXCLUSIVE on the
// parent; checked in pg_locks on PostgreSQL 17). The others take SHARE UPDATE
// EXCLUSIVE. All but REFRESH refuse a transaction block.
var concurrentForms = map[string]concurrentForm{
	"create_index_concurrently":              {"SHARE UPDATE EXCLUSIVE", true},
	"drop_index_concurrently":                {"SHARE UPDATE EXCLUSIVE", true},
	"reindex_concurrently":                   {"SHARE UPDATE EXCLUSIVE", true},
	"detach_partition_concurrently":          {"ACCESS EXCLUSIVE", true},
	"refresh_materialized_view_concurrently": {"EXCLUSIVE", false},
}

// concurrentGaps checks a *_concurrently statement against the transaction
// it runs in (tx, described by where) and its declared lock. A transaction is
// red for every form that refuses a transaction block, and for unknown forms
// (fail closed). A declared lock that contradicts the form is red; UNKNOWN,
// or an unknown form whose lock cannot be checked, is amber.
func concurrentGaps(st Statement, tx bool, where string) (red, amber []string) {
	if !strings.HasSuffix(st.Operation, "_concurrently") {
		return nil, nil
	}
	form, known := concurrentForms[st.Operation]
	if tx && (!known || form.noTxBlock) {
		red = append(red, fmt.Sprintf("statement %d: %s cannot run inside %s", st.N, st.Operation, where))
	}
	switch {
	case st.Lock == "UNKNOWN":
		amber = append(amber, fmt.Sprintf("statement %d: %s has an UNKNOWN lock", st.N, st.Operation))
	case !known:
		amber = append(amber, fmt.Sprintf("statement %d: concurrent operation %s is not known to code; its lock %s is unverified", st.N, st.Operation, st.Lock))
	case st.Lock != form.lock:
		red = append(red, fmt.Sprintf("statement %d: %s takes %s, but the proof declares %s", st.N, st.Operation, form.lock, st.Lock))
	}
	return red, amber
}

// brokeAttackFindings: a broke attack's evidence must be present, usable and
// measure the invariant the attack names; the invariant's predicate (or the
// declared budget) is run on it and its result recorded. Every finding is
// amber: whether the break is red is decided by the caller (required attack,
// required or undeclared invariant). A broke attack always yields at least one
// finding, so it is never green.
func brokeAttackFindings(mode string, atk Attack, byID map[string]Invariant, obs map[string]Observation) []string {
	label := fmt.Sprintf("attack %s (broke) %s", atk.ID, atk.Invariant)
	if len(atk.Evidence) == 0 {
		return []string{fmt.Sprintf("attack %s (broke, %s) cites no evidence", atk.ID, atk.Invariant)}
	}
	ev, gaps := collect(label, atk.Evidence, obs)
	check := Invariant{ID: atk.Invariant, Required: true, Status: StatusHeld, Evidence: atk.Evidence}
	if declared, ok := byID[atk.Invariant]; ok {
		check.BudgetMS = declared.BudgetMS
	}
	r, a := verify(mode, label, check, ev)
	out := append(append(gaps, r...), a...)
	if len(r) == 0 && len(a) == 0 && len(gaps) == 0 {
		out = append(out, label+": the evidence does not show the break (the invariant's check holds on it)")
	}
	if len(r) > 0 {
		out = append(out, fmt.Sprintf("attack %s broke optional invariant %s; a broken attack is never green", atk.ID, atk.Invariant))
	}
	return out
}

// blockedProbes maps a table lock mode to the probe stall kinds it blocks:
// ACCESS EXCLUSIVE conflicts with the reads' ACCESS SHARE, and every mode
// from SHARE up conflicts with the writes' ROW EXCLUSIVE. SHARE UPDATE
// EXCLUSIVE, NONE and UNKNOWN (amber on its own) block neither.
var blockedProbes = map[string][]string{
	"SHARE":               {"write_stall_budget"},
	"SHARE ROW EXCLUSIVE": {"write_stall_budget"},
	"EXCLUSIVE":           {"write_stall_budget"},
	"ACCESS EXCLUSIVE":    {"read_stall_budget", "write_stall_budget"},
}

// lockCoverageGaps: a statement whose lock blocks reads or writes stalls every
// table it locks, whatever its requires say. Each locked table (subject) must
// have the stall invariant of each blocked probe declared required, and a
// measured probe series of that probe on the table. Otherwise the stall on
// that table was not observed: amber.
func lockCoverageGaps(mode string, st Statement, byID map[string]Invariant, all []Observation) []string {
	var gaps []string
	for _, kind := range blockedProbes[st.Lock] {
		bk := budgetKinds[kind]
		for _, s := range st.Subjects {
			id := kind + "." + s
			if inv, ok := byID[id]; !ok || !inv.Required {
				if !slices.Contains(st.Requires, kind) { // else kindCoverageGaps reports it
					gaps = append(gaps, fmt.Sprintf("statement %d locks %s (%s), but %s is unobserved: it is not a required invariant", st.N, s, st.Lock, id))
				}
				continue
			}
			if !slices.ContainsFunc(all, func(o Observation) bool {
				_, usable := measure(o)
				return o.Type == stallSeriesType(mode) && o.Probe == bk.probe && o.Subject == s && o.Error == "" && o.Value != nil && usable
			}) {
				gaps = append(gaps, fmt.Sprintf("statement %d locks %s (%s), but %s is unobserved: no %s probe series of the table", st.N, s, st.Lock, id, bk.probe))
			}
		}
	}
	return gaps
}
