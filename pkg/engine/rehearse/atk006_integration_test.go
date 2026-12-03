//go:build integration

package rehearse_test

import (
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// V-AC1: a plain CREATE INDEX without lock_timeout behind a session holding
// SHARE UPDATE EXCLUSIVE (the autovacuum lock): writes queue behind the
// waiting index build, ATK-006 breaks on a proven write lock wait. ATK-005a's
// reader cannot stage this: ACCESS SHARE does not conflict with SHARE.
func TestATK006_Bad(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V2__idx.sql", "CREATE INDEX customer_interactions_kind_idx ON customer_interactions (kind);\n")
	if got := attackStatus(p, "ATK-006"); got != proof.AttackBroke {
		t.Fatalf("ATK-006 = %q, want broke:\n%s", got, reasonsOf(p))
	}
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red:\n%s", p.Verdict, reasonsOf(p))
	}
	for _, a := range p.Attacks {
		if a.ID == "ATK-006" {
			brokenByLockWait(t, p, "ATK-006", a.Evidence, 200)
		}
	}
}

// V-AC2: the same DDL with a 50 ms lock_timeout gives up with 55P03 inside
// the budget; ATK-006 holds.
func TestATK006_Good(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V2__idx.sql", "SET lock_timeout = '50ms';\nCREATE INDEX customer_interactions_kind_idx ON customer_interactions (kind);\n")
	if got := attackStatus(p, "ATK-006"); got != proof.AttackHeld {
		t.Fatalf("ATK-006 = %q, want held (%s):\n%s", got, attackReport(p, "ATK-006"), reasonsOf(p))
	}
}
