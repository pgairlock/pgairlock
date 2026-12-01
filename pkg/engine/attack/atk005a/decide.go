package atk005a

import (
	"fmt"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Outcome is what one ATK-005a run observed.
type Outcome struct {
	Stopped         string  // the run stopped before measuring (the reason), if not empty
	MigrationWaited bool    // the migration was seen waiting with the reader among its blockers
	ProbeQueued     bool    // a read probe was seen waiting with the migration among its blockers
	MaxReadStallMS  float64 // max read stall over the attack window
	ProbeLowerBound bool    // a read probe hit its statement_timeout
	ProbeErrors     int
	ProbeGaps       int
	BudgetMS        int64
	DDLCompleted    bool
	SQLState        string // of the DDL failure, if any
}

// Decide assigns the status (spec attacks-core, ATK-005a). Every path returns
// an explicit status and a reason:
//   - inconclusive: the run stopped before measuring;
//   - broke: a read stall over the budget (a timed-out probe included), or,
//     after materialization, the DDL failed with any SQLSTATE other than 55P03;
//   - inconclusive: not materialized, or incomplete probe coverage without a
//     stall over the budget;
//   - held: materialized, complete coverage, stall within budget, and the DDL
//     committed or gave up with 55P03.
func Decide(o Outcome) (proof.AttackStatus, string) {
	materialized := o.MigrationWaited && o.ProbeQueued
	switch {
	case o.Stopped != "":
		return proof.AttackInconclusive, o.Stopped
	case o.MaxReadStallMS > float64(o.BudgetMS):
		return proof.AttackBroke, fmt.Sprintf("read stall %.0f ms over the %d ms budget", o.MaxReadStallMS, o.BudgetMS)
	case !materialized:
		return proof.AttackInconclusive, fmt.Sprintf("convoy not materialized (migration waiting=%v, read queued=%v)", o.MigrationWaited, o.ProbeQueued)
	case !o.DDLCompleted && o.SQLState != "55P03":
		return proof.AttackBroke, fmt.Sprintf("after the convoy materialized the DDL failed with %s, not 55P03", o.SQLState)
	case o.ProbeErrors > 0 || o.ProbeGaps > 0 || o.ProbeLowerBound:
		return proof.AttackInconclusive, fmt.Sprintf("incomplete_probe_coverage (%d errors, %d gaps, timed out=%v)", o.ProbeErrors, o.ProbeGaps, o.ProbeLowerBound)
	default:
		return proof.AttackHeld, fmt.Sprintf("read stall %.0f ms within the %d ms budget", o.MaxReadStallMS, o.BudgetMS)
	}
}
