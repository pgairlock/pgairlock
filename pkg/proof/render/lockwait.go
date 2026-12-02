package render

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Rendering of lock_wait/v1 proofs (spec 2026-12-01-lock-attributed-stalls):
// read and write stall budgets are judged on probe_lock_wait_ms, so their
// lines show the lock-wait bounds and, next to them, the total latency
// (probe_stall_ms) that is no longer budgeted. total_latency/v1 proofs never
// reach this file, so their output is unchanged.

// lockStall reports whether kind is a stall budget judged on lock waits.
func lockStall(p proof.Proof, kind string) bool {
	return p.Evaluation == proof.EvalLockWaitV1 && (kind == "read_stall_budget" || kind == "write_stall_budget")
}

// citedOfType returns inv's cited observations of typ on its probe and subject.
func citedOfType(inv proof.Invariant, kind, subject, typ string, obs map[string]proof.Observation) []proof.Observation {
	probe := proof.Probe(strings.TrimSuffix(kind, "_stall_budget"))
	var out []proof.Observation
	for _, id := range inv.Evidence {
		if o, ok := obs[id]; ok && o.Type == typ && o.Probe == probe && (subject == "" || o.Subject == subject) {
			out = append(out, o)
		}
	}
	return out
}

func numText(n *proof.Number) string {
	if n == nil {
		return "?"
	}
	return formatNumber(*n)
}

// totals is "; total 350 ms (O-1)" for the cited total-latency observations.
func totals(inv proof.Invariant, kind, subject string, obs map[string]proof.Observation, sep string) string {
	var parts []string
	for _, o := range citedOfType(inv, kind, subject, "probe_stall_ms", obs) {
		if o.Error != "" || o.Value == nil {
			continue
		}
		prefix := ""
		if o.LowerBound {
			prefix = "≥ "
		}
		parts = append(parts, fmt.Sprintf("total %s%s ms (%s)", prefix, formatNumber(*o.Value), o.ID))
	}
	if len(parts) == 0 {
		return ""
	}
	return sep + strings.Join(parts, ", ")
}

// lockConcerns lists a lock-judged stall budget's lock waits that break it
// (lower bound over budget) or leave it at risk (upper bound over budget,
// whatever the coverage, or a failed sampler), or every one when it is not held.
func lockConcerns(inv proof.Invariant, kind, subject string, obs map[string]proof.Observation) []Concern {
	budget := big.NewRat(*inv.BudgetMS, 1)
	label := budgetLabel(kind)
	label = strings.TrimSuffix(label, " stall")
	tot := totals(inv, kind, subject, obs, "; ")
	var lines []Concern
	for _, o := range citedOfType(inv, kind, subject, proof.ObsProbeLockWait, obs) {
		lo, okL := rat(o.LowerBoundMS)
		up, okU := rat(o.UpperBoundMS)
		over := okL && lo.Cmp(budget) > 0
		if o.Error != "" && !over {
			lines = append(lines, Concern{inv.ID, false, fmt.Sprintf("%s lock sampler error: %s (%s)", label, o.Error, o.ID), []string{o.ID}})
			continue
		}
		// Incomplete coverage puts the budget at risk only when its upper
		// bound (then the total latency) is over the budget.
		risk := !okU || up.Cmp(budget) > 0
		if !over && !risk && inv.Status == proof.StatusHeld {
			continue
		}
		cov := ""
		if o.Coverage != proof.CoverageComplete && o.Coverage != "" {
			cov = ", coverage incomplete: " + o.CoverageReason
		}
		if o.Error != "" { // a proven break stands; the later sampler error is reported with it (review of #287)
			cov += ", lock sampler error: " + o.Error
		}
		text := fmt.Sprintf("%s lock wait %s–%s ms vs budget %s ms%s (%s)%s", label, numText(o.LowerBoundMS), numText(o.UpperBoundMS),
			formatNumber(proof.Number(fmt.Sprint(*inv.BudgetMS))), cov, o.ID, tot)
		lines = append(lines, Concern{inv.ID, over, text, []string{o.ID}})
	}
	return lines
}

// measuredFor is the Measured cell: lockCell for a lock-judged stall budget,
// measuredCell otherwise.
func measuredFor(p proof.Proof, inv proof.Invariant, obs map[string]proof.Observation) string {
	if kind, subject := proof.SplitInvariantID(inv.ID); inv.BudgetMS != nil && lockStall(p, kind) {
		return lockCell(inv, kind, subject, obs)
	}
	return measuredCell(inv, obs)
}

// lockCell is the Measured cell of a lock-judged stall budget:
// "lock wait 0–9.2 ms (O-3), total 350 ms (O-1)".
func lockCell(inv proof.Invariant, kind, subject string, obs map[string]proof.Observation) string {
	var cells []string
	for _, o := range citedOfType(inv, kind, subject, proof.ObsProbeLockWait, obs) {
		if o.Error == "" {
			cells = append(cells, fmt.Sprintf("lock wait %s–%s ms (%s)", numText(o.LowerBoundMS), numText(o.UpperBoundMS), o.ID))
		}
	}
	s := strings.Join(cells, ", ") + totals(inv, kind, subject, obs, ", ")
	if len(cells) == 0 {
		s = strings.TrimPrefix(s, ", ")
	}
	if s == "" {
		return "—"
	}
	return s
}
