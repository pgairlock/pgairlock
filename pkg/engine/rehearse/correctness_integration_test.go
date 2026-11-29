//go:build integration

package rehearse_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// uniqueCR is a change id no concurrent lab user shares.
func uniqueCR() string { return fmt.Sprintf("CR-%d%09d", os.Getpid(), time.Now().UnixNano()%1e9) }

// rehearseFull rehearses a forward file with an optional down migration and declarations.
func rehearseFull(t *testing.T, name, sql string, undo *rehearse.File, decl ...proof.Transformation) proof.Proof {
	t.Helper()
	opts := golden.TestOptions
	a := admin(t, opts)
	return rehearseOptions(t, rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: opts.Database, ChangeID: uniqueCR(), FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: name, SQL: sql}, Undo: undo, HoldMS: 1500, Transformations: decl,
		OldQueries: []attack.Query{{ID: "q001", SQL: "SELECT id, name FROM customers WHERE id = 0"}},
	})
}

// reasonsOn returns the verdict reasons that name invariant id.
func reasonsOn(p proof.Proof, id string) []string {
	_, rs := proof.Evaluate(p)
	var out []string
	for _, r := range rs {
		if strings.Contains(r, id+" ") || strings.HasSuffix(r, id) {
			out = append(out, r)
		}
	}
	return out
}

// #140: the correctness trial and ATK-004 each compare their own checksum
// pair. A declared column_changed backfill whose down migration restores the
// column is held on both sides and never red because one side's checksum is
// compared with the other's (the trial leaves the declared column out, the
// rollback compares every column, and the column order of the two definitions
// differs).
func TestCorrectness_RollbackChecksumsSeparate(t *testing.T) {
	const v = lt + "ALTER TABLE customers ADD COLUMN name_old text;\nUPDATE customers SET name_old = name, name = upper(name);\n" +
		"ALTER TABLE customers RENAME COLUMN name_old TO name_backup;\n"
	const u = lt + "UPDATE customers SET name = name_backup;\nALTER TABLE customers DROP COLUMN name_backup;\n"
	decl := proof.Transformation{Kind: proof.ColumnChanged, Table: "public.customers", Column: "name"}
	p := rehearseFull(t, "V140__backfill.sql", v, &rehearse.File{Name: "U140__backfill.sql", SQL: u}, decl)
	if s := attackStatus(p, "ATK-004"); s != proof.AttackHeld {
		t.Fatalf("ATK-004 = %s (%s), want held", s, attackReport(p, "ATK-004"))
	}
	for _, id := range []string{"data_preserved.public.customers", "rollback_restores_data.public.customers"} {
		if inv := invariant(p, id); inv.Status != proof.StatusHeld {
			t.Fatalf("%s = %+v, want held\n%s", id, inv, reasonsOf(p))
		}
		if rs := reasonsOn(p, id); len(rs) > 0 {
			t.Fatalf("%s must not be contradicted by the other comparison's checksums:\n%s", id, strings.Join(rs, "\n"))
		}
	}
	if p.Verdict == proof.VerdictRed {
		t.Fatalf("verdict red\n%s", reasonsOf(p))
	}

	// The rollback still compares the declared column: a down migration that
	// leaves the backfilled values in place breaks ATK-004 and the proof is red.
	const keep = lt + "ALTER TABLE customers DROP COLUMN name_backup;\n"
	p = rehearseFull(t, "V140__backfill.sql", v, &rehearse.File{Name: "U140__keep.sql", SQL: keep}, decl)
	if inv := invariant(p, "rollback_restores_data.public.customers"); inv.Status != proof.StatusBroken || p.Verdict != proof.VerdictRed {
		t.Fatalf("U not restoring the declared column: rollback_restores_data = %+v, verdict %s, want broken and red\n%s", inv, p.Verdict, reasonsOf(p))
	}
	if inv := invariant(p, "data_preserved.public.customers"); inv.Status != proof.StatusHeld || len(reasonsOn(p, "data_preserved.public.customers")) > 0 {
		t.Fatalf("a rollback failure must not be reported as data_preserved: %+v\n%s", inv, reasonsOf(p))
	}
}

// #140 (P2): a column_changed on a primary-key column leaves no key to order
// the after side by; both sides are then ordered by the encoded row, so the
// other columns still compare equal.
func TestCorrectness_DeclaredPrimaryKeyChanged(t *testing.T) {
	const sql = lt + "ALTER TABLE customer_interactions ADD COLUMN note text;\nUPDATE customer_interactions SET id = -id;\n"
	const id = "data_preserved.public.customer_interactions"
	decl := proof.Transformation{Kind: proof.ColumnChanged, Table: "public.customer_interactions", Column: "id"}
	p := rehearseFull(t, "V141__pk.sql", sql, nil, decl)
	if inv := invariant(p, id); inv.Status != proof.StatusHeld || len(reasonsOn(p, id)) > 0 {
		t.Fatalf("declared change of the key column: %s = %+v, want held\n%s", id, inv, reasonsOf(p))
	}
	// Another column changing is still broken.
	const other = lt + "ALTER TABLE customer_interactions ADD COLUMN note text;\nUPDATE customer_interactions SET id = -id, kind = kind || 'x';\n"
	if inv := invariant(rehearseFull(t, "V142__pk.sql", other, nil, decl), id); inv.Status != proof.StatusBroken {
		t.Fatalf("change outside the declared key column: %s = %+v, want broken", id, inv)
	}
}

// T19.1 (R-AC15): an undeclared DELETE of every tenth interaction loses rows:
// rows_preserved is broken and the proof is red.
func TestCorrectness_UndeclaredDeleteBreaksRows(t *testing.T) {
	const id = "rows_preserved.public.customer_interactions"
	p := rehearseFull(t, "V191__delete.sql", "DELETE FROM customer_interactions WHERE id % 10 = 0;\n", nil)
	if inv := invariant(p, id); inv.Status != proof.StatusBroken {
		t.Fatalf("%s = %+v, want broken\n%s", id, inv, reasonsOf(p))
	}
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red\n%s", p.Verdict, reasonsOf(p))
	}
}

// T19.4 (R-AC13): the correctness trial runs on its own clone, not the
// performance trial's, and without workload: none of its observations comes
// from a probe.
func TestCorrectness_OwnCloneWithoutProbes(t *testing.T) {
	p := rehearseFull(t, "V194__add.sql", lt+"ALTER TABLE customers ADD COLUMN note text;\n", nil)
	var perf, corr *proof.Trial
	for i := range p.Trials {
		switch p.Trials[i].Kind {
		case proof.TrialPerformance:
			perf = &p.Trials[i]
		case proof.TrialCorrectness:
			corr = &p.Trials[i]
		}
	}
	if perf == nil || corr == nil {
		t.Fatalf("want a performance and a correctness trial, got %+v", p.Trials)
	}
	if corr.Clone == "" || corr.Clone == perf.Clone {
		t.Fatalf("correctness clone %q must differ from the performance clone %q", corr.Clone, perf.Clone)
	}
	byID := map[string]proof.Observation{}
	for _, o := range p.Observations {
		byID[o.ID] = o
	}
	sawChecksum := false
	for _, id := range corr.ObservationIDs {
		o, ok := byID[id]
		if !ok {
			t.Fatalf("correctness trial cites missing observation %s", id)
		}
		if o.Probe != "" || strings.HasPrefix(o.Type, "probe_") || strings.HasPrefix(o.Type, "workload_") {
			t.Fatalf("correctness trial has a probe or workload observation: %+v", o)
		}
		sawChecksum = sawChecksum || o.Type == "table_checksum_before"
	}
	if !sawChecksum || corr.WorkloadSHA != "" || corr.OfferedQPS != nil {
		t.Fatalf("correctness trial: checksum seen %v, workload %q, offered %v", sawChecksum, corr.WorkloadSHA, corr.OfferedQPS)
	}
}
