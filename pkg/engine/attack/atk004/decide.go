package atk004

import (
	"fmt"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Held: empty schema diff within the model and equal data; a column order
// difference only is a warning, never a status change. Broke: U failed, the
// diff is not empty, or data differs. Inconclusive: no U (no_down_migration),
// a statement touching an object outside the model, or the run stopped before
// the comparison (clones, V failing, snapshot).

// facts is what one ATK-004 run measured.
type facts struct {
	noUndo        bool
	unsupported   []string // statements outside the comparison model
	stopped       string   // the run stopped before comparing (the explanation), if not empty
	undoFailed    bool
	undoStatement int // failing statement of U
	undoSQLState  string
	undoError     string
	changes       []Change           // schema diff of work against reference
	data          []attack.TableData // data comparison per table
	compared      int                // objects in the reference snapshot
	subjects      []string           // tables the plan touches
}

// decide returns the status and the explanation that follows the report's prefix.
func decide(f facts) (proof.AttackStatus, string) {
	switch {
	case f.noUndo:
		return proof.AttackInconclusive, "expected a down migration, got none (no_down_migration)."
	case len(f.unsupported) > 0:
		return proof.AttackInconclusive, fmt.Sprintf("expected only objects inside the comparison model, got %s.", strings.Join(f.unsupported, ", "))
	case f.stopped != "":
		return proof.AttackInconclusive, f.stopped
	case f.undoFailed:
		return proof.AttackBroke, fmt.Sprintf("expected U to succeed, got statement %d failing with %s: %s.", f.undoStatement, f.undoSQLState, f.undoError)
	case len(f.changes) > 0:
		return proof.AttackBroke, fmt.Sprintf("expected an empty schema diff, got %d difference(s): %s.", len(f.changes), describe(f.changes))
	}
	var dataBad []string
	for _, d := range f.data {
		switch {
		case d.Err != nil:
			dataBad = append(dataBad, d.Table+": "+d.Err.Error())
		case d.SHARef != d.SHAWork:
			dataBad = append(dataBad, fmt.Sprintf("%s: data differs (%d rows before, %d after)", d.Table, d.RowsRef, d.RowsWork))
		}
	}
	if len(dataBad) > 0 {
		return proof.AttackBroke, fmt.Sprintf("expected the data restored, got %s.", strings.Join(dataBad, "; "))
	}
	return proof.AttackHeld, fmt.Sprintf("expected an empty schema diff and equal data, got an empty diff (%d objects compared) and equal checksums on %s.", f.compared, strings.Join(f.subjects, ", "))
}
