package atk003

import (
	"fmt"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Held: the cancel was confirmed (57014), an invalid index was detected, the
// repair (DROP INDEX CONCURRENTLY, then retry) succeeded and 0 invalid indexes
// are left. Broke: the repair failed, an invalid index remains, or a re-run of
// the file (IF NOT EXISTS) left an invalid index. Inconclusive: no build phase
// was observed before the statement finished, the cancel was not confirmed, no
// invalid index appeared, or the run stopped before measuring.

// cancelFacts is what the interruption of the build measured.
type cancelFacts struct {
	stopped   string   // the run stopped before measuring (the explanation), if not empty
	cancelled bool     // a build phase was observed and pg_cancel_backend succeeded
	confirmed bool     // the statement failed with 57014
	buildErr  string   // fmt.Sprint of the statement's error
	phase     string   // the build phase the cancel hit
	invalid   []string // invalid indexes after the cancel
}

// facts is what one ATK-003 run measured.
type facts struct {
	cancelFacts
	rerunLeft    []string // invalid indexes a successful re-run of the file left
	rerunObs     string   // observation id of the re-run
	rerunWarning string   // note on a failed re-run (formatted, may be empty)
	repaired     []string // invalid indexes the repair dropped
	repairFailed bool
	repairErr    string // fmt.Sprint of the repair error
	repairState  string // SQLSTATE of the repair error
	after        []string
	repairObs    string // observation id of the repair
}

// decideCancel decides a run whose interruption did not produce the state the
// repair needs; stop is false when the run goes on to the repair.
func decideCancel(c cancelFacts) (status proof.AttackStatus, why string, stop bool) {
	switch {
	case c.stopped != "":
		return proof.AttackInconclusive, c.stopped, true
	case !c.cancelled:
		return proof.AttackInconclusive, fmt.Sprintf("expected to observe a build phase and cancel it, got the statement finishing first (%s); table too small?", c.buildErr), true
	case !c.confirmed:
		return proof.AttackInconclusive, fmt.Sprintf("expected the cancel to be confirmed with 57014, got %s.", c.buildErr), true
	case len(c.invalid) == 0:
		return proof.AttackInconclusive, fmt.Sprintf("expected an invalid index after the cancel in phase %q, got none.", c.phase), true
	}
	return "", "", false
}

// decide returns the status and the explanation that follows the report's prefix.
func decide(f facts) (proof.AttackStatus, string) {
	if status, why, stop := decideCancel(f.cancelFacts); stop {
		return status, why
	}
	switch {
	case len(f.rerunLeft) > 0:
		repairNote := "the documented repair (DROP INDEX CONCURRENTLY, then retry) left 0 invalid"
		if f.repairFailed || len(f.after) > 0 {
			repairNote = fmt.Sprintf("the documented repair also failed (%s, %v invalid)", f.repairErr, f.after)
		}
		return proof.AttackBroke, fmt.Sprintf("cancelled in phase %q (57014) leaving %v invalid, expected a re-run of the file to leave every index valid, got %v still invalid (%s) because IF NOT EXISTS skips an invalid index; %s (%s). Drop the index first with DROP INDEX CONCURRENTLY IF EXISTS before the CREATE INDEX CONCURRENTLY.",
			f.phase, f.invalid, f.rerunLeft, f.rerunObs, repairNote, f.repairObs)
	case f.repairFailed:
		return proof.AttackBroke, fmt.Sprintf("cancelled in phase %q (57014) leaving %d invalid index(es), expected DROP INDEX CONCURRENTLY + retry to succeed, got %s %s.%s", f.phase, len(f.repaired), f.repairState, f.repairErr, f.rerunWarning)
	case len(f.after) > 0:
		return proof.AttackBroke, fmt.Sprintf("expected no invalid index after the repair, got %v.%s", f.after, f.rerunWarning)
	}
	return proof.AttackHeld, fmt.Sprintf("cancelled in phase %q (57014) leaving %v invalid, expected DROP INDEX CONCURRENTLY + retry to leave every index valid, got 0 invalid indexes.%s", f.phase, f.repaired, f.rerunWarning)
}
