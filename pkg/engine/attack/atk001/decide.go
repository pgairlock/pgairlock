package atk001

import (
	"fmt"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Held: every selected previous-version query ran without an error. Broke: any
// query failed (the explanation names query id and SQLSTATE). Inconclusive: no
// selected query references a touched table, the migration failed on the attack
// clone, or the run stopped before the queries ran.

// facts is what one ATK-001 run measured.
type facts struct {
	selected        int      // previous-version queries that reference a touched table
	stopped         string   // the run stopped before measuring (the report text), if not empty
	migrationFailed bool     // the migration failed on the attack clone
	sqlState        string   // of that failure
	broken          []string // "<query id>: <SQLSTATE> <message>" of each failed query
}

// decide returns the status and the report.
func decide(f facts) (proof.AttackStatus, string) {
	switch {
	case f.selected == 0:
		return proof.AttackInconclusive, "Tried the previous-version queries, expected at least one to reference a touched table, got none (catalog empty or unrelated)."
	case f.stopped != "":
		return proof.AttackInconclusive, f.stopped
	case f.migrationFailed:
		return proof.AttackInconclusive, fmt.Sprintf("Tried the previous-version queries, but the migration failed on the attack clone (%s).", f.sqlState)
	case len(f.broken) > 0:
		return proof.AttackBroke, fmt.Sprintf("Tried %d previous-version queries, expected 0 errors, got %s.", f.selected, strings.Join(f.broken, "; "))
	}
	return proof.AttackHeld, fmt.Sprintf("Tried %d previous-version queries, expected 0 errors, got 0.", f.selected)
}
