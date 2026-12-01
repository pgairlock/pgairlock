package atk003

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestDecide(t *testing.T) {
	cancel := cancelFacts{cancelled: true, confirmed: true, buildErr: "ERROR: canceling statement due to user request (SQLSTATE 57014)",
		phase: "building index: scanning table", invalid: []string{"public.t_x_idx"}}
	ok := facts{cancelFacts: cancel, repaired: []string{"public.t_x_idx"}, repairErr: "<nil>"}
	const w = " Warning: a re-run of the file as authored (IF NOT EXISTS) failed: 42P07 boom."
	for _, c := range []struct {
		name string
		mod  func(f *facts)
		want proof.AttackStatus
		why  string
	}{
		{"inconclusive: stopped before measuring", func(f *facts) { *f = facts{cancelFacts: cancelFacts{stopped: "got no clone: boom."}} },
			proof.AttackInconclusive, "got no clone: boom."},
		{"inconclusive: statement finished first", func(f *facts) { f.cancelled, f.confirmed, f.buildErr = false, false, "<nil>" },
			proof.AttackInconclusive, "expected to observe a build phase and cancel it, got the statement finishing first (<nil>); table too small?"},
		{"inconclusive: cancel not confirmed", func(f *facts) { f.confirmed, f.buildErr = false, "<nil>" },
			proof.AttackInconclusive, "expected the cancel to be confirmed with 57014, got <nil>."},
		{"inconclusive: no invalid index", func(f *facts) { f.invalid = nil },
			proof.AttackInconclusive, `expected an invalid index after the cancel in phase "building index: scanning table", got none.`},
		{"broke: re-run left an invalid index, repair worked", func(f *facts) { f.rerunLeft, f.rerunObs, f.repairObs = []string{"public.t_x_idx"}, "O-2", "O-3" },
			proof.AttackBroke, `cancelled in phase "building index: scanning table" (57014) leaving [public.t_x_idx] invalid, expected a re-run of the file to leave every index valid, got [public.t_x_idx] still invalid (O-2) because IF NOT EXISTS skips an invalid index; the documented repair (DROP INDEX CONCURRENTLY, then retry) left 0 invalid (O-3). Drop the index first with DROP INDEX CONCURRENTLY IF EXISTS before the CREATE INDEX CONCURRENTLY.`},
		{"broke: re-run left an invalid index, repair failed too", func(f *facts) {
			f.rerunLeft, f.rerunObs, f.repairObs, f.after = []string{"public.t_x_idx"}, "O-2", "O-3", []string{"public.t_x_idx"}
		}, proof.AttackBroke, `cancelled in phase "building index: scanning table" (57014) leaving [public.t_x_idx] invalid, expected a re-run of the file to leave every index valid, got [public.t_x_idx] still invalid (O-2) because IF NOT EXISTS skips an invalid index; the documented repair also failed (<nil>, [public.t_x_idx] invalid) (O-3). Drop the index first with DROP INDEX CONCURRENTLY IF EXISTS before the CREATE INDEX CONCURRENTLY.`},
		{"broke: repair failed", func(f *facts) { f.repairFailed, f.repairState, f.repairErr, f.rerunWarning = true, "23505", "dup", w },
			proof.AttackBroke, `cancelled in phase "building index: scanning table" (57014) leaving 1 invalid index(es), expected DROP INDEX CONCURRENTLY + retry to succeed, got 23505 dup.` + w},
		{"broke: invalid index after the repair", func(f *facts) { f.after = []string{"public.t_x_idx"} },
			proof.AttackBroke, "expected no invalid index after the repair, got [public.t_x_idx]."},
		{"held", func(f *facts) {}, proof.AttackHeld,
			`cancelled in phase "building index: scanning table" (57014) leaving [public.t_x_idx] invalid, expected DROP INDEX CONCURRENTLY + retry to leave every index valid, got 0 invalid indexes.`},
	} {
		f := ok
		c.mod(&f)
		got, why := decide(f)
		if got != c.want || why != c.why {
			t.Errorf("%s:\n got %q %q\nwant %q %q", c.name, got, why, c.want, c.why)
		}
	}
}

func TestDecideCancelGoesOn(t *testing.T) {
	if st, why, stop := decideCancel(cancelFacts{cancelled: true, confirmed: true, invalid: []string{"i"}}); stop || st != "" || why != "" {
		t.Errorf("a confirmed cancel with an invalid index must go on to the repair, got %q %q %v", st, why, stop)
	}
}
