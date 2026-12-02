//go:build integration

package rehearse_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

func TestMain(m *testing.M) { labtest.Main(m) }

func admin(t *testing.T, opts golden.Options) *pgx.Conn {
	t.Helper()
	dsn := labtest.DSN(t)
	ctx := context.Background()
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(ctx) })
	if err := golden.EnsureTemplate(ctx, a, opts); err != nil {
		t.Fatal(err)
	}
	return a
}

// roles creates least-privilege roles for this test only (never the shared lab roles).
func roles(t *testing.T, a *pgx.Conn) *rehearse.Roles {
	t.Helper()
	cfg, _ := labtest.Roles(t, a)
	return &rehearse.Roles{Rehearse: rehearse.Credential(cfg.Rehearse), Probe: rehearse.Credential(cfg.Probe)}
}

func rehearseFile(t *testing.T, opts golden.Options, name, sql string) proof.Proof {
	t.Helper()
	return rehearseWithUndo(t, opts, name, sql, nil)
}

func rehearseWithUndo(t *testing.T, opts golden.Options, name, sql string, undo *rehearse.File) proof.Proof {
	t.Helper()
	a := admin(t, opts)
	return rehearseWithRoles(t, opts, a, roles(t, a), name, sql, undo)
}

func rehearseWithRoles(t *testing.T, opts golden.Options, a *pgx.Conn, ro *rehearse.Roles, name, sql string, undo *rehearse.File) proof.Proof {
	t.Helper()
	return rehearseOptions(t, rehearse.Options{
		Admin: a, Roles: ro, Template: opts.Database, ChangeID: "CR-1", FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: name, SQL: sql}, Undo: undo,
		HoldMS:     1500,
		OldQueries: []attack.Query{{ID: "q001", SQL: "SELECT id, name FROM customers WHERE id = 0"}},
	})
}

// rehearseDeclared rehearses a forward file with declared expected transformations.
func rehearseDeclared(t *testing.T, opts golden.Options, name, sql string, decl ...proof.Transformation) proof.Proof {
	t.Helper()
	a := admin(t, opts)
	return rehearseOptions(t, rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: opts.Database, ChangeID: "CR-1", FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: name, SQL: sql}, HoldMS: 1500, Transformations: decl,
	})
}

func rehearseOptions(t *testing.T, o rehearse.Options) proof.Proof {
	t.Helper()
	name := o.Forward.Name
	res, err := rehearse.Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	p := res.Proof
	b, _ := json.Marshal(p)
	if err := schema.Validate("proof.v1.json", b); err != nil {
		t.Fatalf("proof does not validate against schema/proof.v1.json: %v\n%s", err, b)
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		t.Fatalf("stored verdict %s, computed %s", p.Verdict, got)
	}
	if d, _ := proof.Digest(p); d != p.ProofDigest {
		t.Fatalf("digest mismatch")
	}
	v, reasons := proof.Evaluate(p)
	t.Logf("%s: verdict %s", name, v)
	for _, r := range reasons {
		t.Logf("  reason: %s", r)
	}
	for _, at := range p.Attacks {
		t.Logf("  attack %s %s: %s", at.ID, at.Status, at.Report)
	}
	return p
}

func reasonsOf(p proof.Proof) string { _, r := proof.Evaluate(p); return strings.Join(r, "\n") }

func attackStatus(p proof.Proof, id string) proof.AttackStatus {
	for _, a := range p.Attacks {
		if a.ID == id {
			return a.Status
		}
	}
	return ""
}

func invariant(p proof.Proof, id string) proof.Invariant {
	for _, i := range p.Invariants {
		if i.ID == id {
			return i
		}
	}
	return proof.Invariant{}
}

// R-AC6: a plain CREATE INDEX on the 1M-row table breaks the write budget
// while read probes cover the build window and stay within the read budget.
func TestRehearse_PlainIndexIsRed(t *testing.T) {
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "CREATE INDEX ON customer_interactions (kind);\n")
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red:\n%s", p.Verdict, reasonsOf(p))
	}
	if inv := invariant(p, "write_stall_budget.public.customer_interactions"); inv.Status != proof.StatusBroken {
		t.Fatalf("write budget invariant %+v, want broken", inv)
	}
	// SHARE blocks writes, not reads, so the plan requires no read invariant.
	// RecordProbeIn emits probe_gap for incomplete migration-window coverage.
	performanceIDs := make(map[string]bool)
	for _, trial := range p.Trials {
		if trial.Kind == proof.TrialPerformance {
			for _, id := range trial.ObservationIDs {
				performanceIDs[id] = true
			}
		}
	}
	readStallFound := false
	for _, o := range p.Observations {
		if !performanceIDs[o.ID] || o.Subject != "public.customer_interactions" || o.Probe != proof.ProbeRead {
			continue
		}
		switch o.Type {
		case "probe_error", "probe_gap":
			t.Fatalf("read probes must cover the build window without errors or gaps: %+v", o)
		case "probe_stall_ms":
			if o.Value == nil || o.Error != "" || o.LowerBound {
				t.Fatalf("read probe max stall must be measured: %+v", o)
			}
			stall, err := strconv.ParseFloat(o.Value.String(), 64)
			if err != nil || !(stall >= 0 && stall <= 200) {
				t.Fatalf("read probe max stall %s ms, want within 200 ms (parse error: %v)", o.Value.String(), err)
			}
			readStallFound = true
		}
	}
	if !readStallFound {
		t.Fatal("missing performance-trial read probe series for public.customer_interactions")
	}
	if inv := invariant(p, "rows_preserved.public.customer_interactions"); inv.Status != proof.StatusHeld {
		t.Fatalf("rows_preserved %+v", inv)
	}
	if attackStatus(p, "ATK-005b") != proof.AttackBroke {
		t.Fatalf("ATK-005b = %s, want broke", attackStatus(p, "ATK-005b"))
	}
	// L-AC1 (rehearsal part): the break is a proven lock wait. The write
	// invariant and ATK-005b each cite a probe_lock_wait_ms of their own
	// series whose lower bound exceeds the budget, waiting on the relation.
	inv := invariant(p, "write_stall_budget.public.customer_interactions")
	brokenByLockWait(t, p, "write invariant", inv.Evidence, *inv.BudgetMS)
	for _, a := range p.Attacks {
		if a.ID == "ATK-005b" {
			brokenByLockWait(t, p, "ATK-005b", a.Evidence, *inv.BudgetMS)
		}
	}
}

// R-AC7 + ATK-003: CONCURRENTLY in a no-transaction file holds the write
// budget, and ATK-003 interrupts the build, finds the invalid index and
// recovers (DROP INDEX CONCURRENTLY + retry): the proof is green on all three
// fresh-clone rehearsals (pass^3), enforced by the required integration job.
func TestRehearse_ConcurrentIndexIsGreenWhenItRecovers(t *testing.T) {
	for run := 1; run <= 3; run++ {
		t.Run(fmt.Sprintf("run_%d", run), func(t *testing.T) {
			// Each call creates and drops fresh trial clones; never reuse a proof.
			p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);\n")
			// The stall budget is judged on lock waits (lock_wait/v1): host
			// noise alone cannot break it. The only amber allowed is a lock
			// sampler that could not keep coverage, stated as such; the
			// held-under-load claim itself is L-AC2 (TestRehearse_ConcurrentIndexHoldsUnderLoad).
			lockWaitEvidence(t, p)
			if p.Verdict != proof.VerdictGreen {
				if _, reasons := proof.Evaluate(p); p.Verdict != proof.VerdictAmber || !onlyLockCoverage(reasons) {
					t.Fatalf("verdict %s, want green (or amber for lock-sampler coverage only):\n%s", p.Verdict, reasonsOf(p))
				}
				t.Logf("amber for lock-sampler coverage only:\n%s", reasonsOf(p))
			}
			if attackStatus(p, "ATK-003") != proof.AttackHeld {
				t.Fatalf("ATK-003 = %s, want held", attackStatus(p, "ATK-003"))
			}
			if inv := invariant(p, "no_invalid_index.public.customer_interactions"); inv.Status != proof.StatusHeld || len(inv.Evidence) < 2 {
				t.Fatalf("no_invalid_index %+v, want held with cancel and repair evidence", inv)
			}
			if inv := invariant(p, "write_stall_budget.public.customer_interactions"); inv.Status == proof.StatusBroken ||
				(inv.Status == proof.StatusUnobserved && p.Verdict == proof.VerdictGreen) {
				t.Fatalf("write budget %+v, want held (or unobserved with its lock-coverage reason)", inv)
			}
		})
	}
}

// ATK-003 bad fixture: a unique index over duplicates cannot be recovered by a retry.
func TestRehearse_ConcurrentUniqueIndexOnDuplicatesIsRed(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V2__uniq.sql", "-- pgairlock:no-transaction\nCREATE UNIQUE INDEX CONCURRENTLY ON customer_interactions (kind);\n")
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red", p.Verdict)
	}
	if s := attackStatus(p, "ATK-003"); s == proof.AttackHeld {
		t.Fatal("ATK-003 must not hold for an index that cannot be rebuilt")
	}
}

// A-AC1: ADD COLUMN without lock_timeout behind a long reader: ATK-005a breaks.
func TestRehearse_AddColumnWithoutLockTimeoutIsRedViaConvoy(t *testing.T) {
	start := time.Now()
	p := rehearseFile(t, golden.TestOptions, "V3__col.sql", "ALTER TABLE customer_interactions ADD COLUMN note text;\n")
	t.Logf("took %v", time.Since(start))
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red:\n%s", p.Verdict, reasonsOf(p))
	}
	if attackStatus(p, "ATK-005a") != proof.AttackBroke {
		t.Fatalf("ATK-005a = %s, want broke", attackStatus(p, "ATK-005a"))
	}
	// The quiet performance trial alone is within budget: the red comes from the attack.
	if inv := invariant(p, "read_stall_budget.public.customer_interactions"); inv.Status != proof.StatusHeld {
		t.Fatalf("performance-trial read budget %+v, want held", inv)
	}
}

// A-AC2: the same DDL with SET lock_timeout = '50ms' is green: the trial is
// within budget, ATK-005a holds (the DDL gives up with 55P03 inside the
// budget), and rows and data are preserved. The v0.1 workload is the probe
// series, recorded as such; replay is informational not_checked only.
func TestRehearse_AddColumnWithLockTimeoutIsGreen(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V3__col.sql", "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN note text;\n")
	if p.Verdict != proof.VerdictGreen {
		t.Fatalf("verdict %s, want green:\n%s", p.Verdict, reasonsOf(p))
	}
	probesWorkloadRecorded(t, p)
	if attackStatus(p, "ATK-005a") != proof.AttackHeld {
		t.Fatalf("ATK-005a = %s, want held", attackStatus(p, "ATK-005a"))
	}
	for _, id := range []string{"rows_preserved.public.customer_interactions", "data_preserved.public.customer_interactions"} {
		if inv := invariant(p, id); inv.Status != proof.StatusHeld {
			t.Fatalf("%s = %+v", id, inv)
		}
	}
}

// R-AC18: CONCURRENTLY in a transactional file fails (25001) and is red.
func TestRehearse_ConcurrentlyInTransactionalFileIsRed(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V4__idx.sql", "CREATE INDEX CONCURRENTLY ON customer_interactions (kind);\n")
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red", p.Verdict)
	}
	if r := reasonsOf(p); !strings.Contains(r, "25001") {
		t.Fatalf("want the 25001 migration failure among reasons:\n%s", r)
	}
}

// Unknown statements can never be green.
func TestRehearse_UnknownStatementIsNotGreen(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V5__x.sql", "SET lock_timeout = '50ms';\nUPDATE customers SET name = name WHERE id = 0;\n")
	if p.Verdict == proof.VerdictGreen {
		t.Fatal("a statement the plan does not model must not be green")
	}
}

// probesWorkloadRecorded asserts the probes-only workload is recorded
// honestly: workload_kind = probes, measured offered and completed probe QPS
// (also on the trial), no errored workload observation, and the replay
// not_checked entry.
func probesWorkloadRecorded(t *testing.T, p proof.Proof) {
	t.Helper()
	types := map[string]proof.Observation{}
	for _, o := range p.Observations {
		types[o.Type] = o
		if o.Type == "workload_completed" {
			t.Fatalf("a probes-only trial must not carry workload_completed: %+v", o)
		}
	}
	for _, typ := range []string{"workload_kind", "probe_offered_qps", "probe_completed_qps"} {
		o, ok := types[typ]
		if !ok || o.Error != "" || o.Value == nil || o.Subject != rehearse.WorkloadKindProbes {
			t.Fatalf("%s: %+v (present %v)", typ, o, ok)
		}
	}
	for _, tr := range p.Trials {
		if tr.Kind == proof.TrialPerformance && (tr.OfferedQPS == nil || tr.OfferedQPS.String() == "0" || tr.CompletedQPS == nil || tr.CompletedQPS.String() == "0") {
			t.Fatalf("performance trial QPS not measured: offered %v completed %v", tr.OfferedQPS, tr.CompletedQPS)
		}
	}
	listed := false
	for _, nc := range p.NotChecked {
		listed = listed || nc.What == "application workload replay (not run in v0.1)"
	}
	if !listed {
		t.Fatalf("not_checked lacks the replay entry: %+v", p.NotChecked)
	}
}

// Security regression: the migration runs as pgairlock_rehearse, so statements
// that need superuser or a dangerous predefined role fail with a permission
// error (42501), the migration is red, and nothing happens outside the clone.
func TestRehearse_MigrationRunsWithLeastPrivilege(t *testing.T) {
	a := admin(t, golden.TestOptions)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = a.Exec(ctx, "ALTER SYSTEM RESET log_min_duration_statement")
		_, _ = a.Exec(ctx, "SELECT pg_reload_conf()")
	})
	cases := map[string]string{
		"copy_to_program":  "COPY (SELECT 1) TO PROGRAM 'id'",
		"create_extension": "CREATE EXTENSION dblink",
		"alter_system":     "ALTER SYSTEM SET log_min_duration_statement = 12345",
		"drop_golden":      "DROP DATABASE " + golden.TestTemplate,
		"set_role":         "SET ROLE postgres",
		"read_file":        "SELECT pg_read_file('/etc/passwd')",
	}
	for name, stmt := range cases {
		t.Run(name, func(t *testing.T) {
			p := rehearseFile(t, golden.TestOptions, "V9__"+name+".sql", "-- pgairlock:no-transaction\n"+stmt+";\n")
			if p.Verdict != proof.VerdictRed {
				t.Fatalf("verdict %s, want red", p.Verdict)
			}
			for _, tr := range p.Trials {
				if tr.MigrationCompleted || !strings.Contains(tr.MigrationError, "SQLSTATE 42501") {
					t.Fatalf("%s trial: completed=%v error=%q, want a 42501 permission error", tr.Kind, tr.MigrationCompleted, tr.MigrationError)
				}
			}
		})
	}
	// Nothing changed outside the clones.
	var tmpl bool
	if err := a.QueryRow(ctx, `SELECT datistemplate FROM pg_database WHERE datname = $1`, golden.TestTemplate).Scan(&tmpl); err != nil || !tmpl {
		t.Fatalf("golden template damaged: %v %v", tmpl, err)
	}
	var auto int
	_ = a.QueryRow(ctx, `SELECT count(*) FROM pg_file_settings WHERE name = 'log_min_duration_statement' AND setting = '12345'`).Scan(&auto)
	if auto != 0 {
		t.Fatal("ALTER SYSTEM reached the server configuration")
	}
	var ext int
	_ = a.QueryRow(ctx, `SELECT count(*) FROM pg_extension WHERE extname = 'dblink'`).Scan(&ext)
	if ext != 0 {
		t.Fatal("dblink installed in the maintenance database")
	}
}

// Probes connect as the probe role and migrations as the rehearse role, never as the admin.
func TestRehearse_SessionsUseLabRoles(t *testing.T) {
	a := admin(t, golden.TestOptions)
	ro := roles(t, a)
	// The role names are generated identifiers (pgairlock_test_<kind>_<hex>), safe in a literal.
	check := fmt.Sprintf(`DO $$ BEGIN
  IF current_user <> '%[1]s' OR session_user <> '%[1]s' THEN
    RAISE EXCEPTION 'migration runs as %%/%%', current_user, session_user; END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_stat_activity WHERE application_name LIKE 'pgairlock_probe_%%') THEN
    RAISE EXCEPTION 'no probe session'; END IF;
  IF EXISTS (SELECT 1 FROM pg_stat_activity WHERE application_name LIKE 'pgairlock_probe_%%' AND usename <> '%[2]s') THEN
    RAISE EXCEPTION 'a probe runs as another role'; END IF;
END $$`, ro.Rehearse.User, ro.Probe.User)
	sql := "-- pgairlock:no-transaction\nSET lock_timeout = '50ms';\n" + check + ";\nALTER TABLE customers ADD COLUMN segment text;\n"
	p := rehearseWithRoles(t, golden.TestOptions, a, ro, "V8__who.sql", sql, nil)
	for _, tr := range p.Trials {
		if tr.Kind == proof.TrialPerformance && !tr.MigrationCompleted {
			t.Fatalf("performance trial: %s", tr.MigrationError)
		}
	}
}

func attackReport(p proof.Proof, id string) string {
	for _, a := range p.Attacks {
		if a.ID == id {
			return a.Report
		}
	}
	return ""
}

const lt = "SET lock_timeout = '50ms';\n"

// A-AC8: a rename undone by the reverse rename restores schema and data.
func TestATK004_Restores(t *testing.T) {
	p := rehearseWithUndo(t, golden.TestOptions, "V6__rename.sql", lt+"ALTER TABLE customers RENAME COLUMN name TO full_name;\n",
		&rehearse.File{Name: "U6__rename.sql", SQL: lt + "ALTER TABLE customers RENAME COLUMN full_name TO name;\n"})
	if s := attackStatus(p, "ATK-004"); s != proof.AttackHeld {
		t.Fatalf("ATK-004 = %s (%s), want held", s, attackReport(p, "ATK-004"))
	}
	for _, id := range []string{"rollback_restores_schema", "rollback_restores_data.public.customers"} {
		if inv := invariant(p, id); inv.Status != proof.StatusHeld {
			t.Fatalf("%s = %+v", id, inv)
		}
	}
}

// A-AC9: a column restored at a different position: held plus a column-order warning.
func TestATK004_ColumnOrderWarning(t *testing.T) {
	v := "-- pgairlock:no-transaction\n" + lt + "ALTER TABLE customers ADD COLUMN name2 text;\nUPDATE customers SET name2 = name;\nALTER TABLE customers DROP COLUMN name;\n"
	u := lt + "ALTER TABLE customers RENAME COLUMN name2 TO name;\n"
	p := rehearseWithUndo(t, golden.TestOptions, "V7__move.sql", v, &rehearse.File{Name: "U7__move.sql", SQL: u})
	if s := attackStatus(p, "ATK-004"); s != proof.AttackHeld {
		t.Fatalf("ATK-004 = %s (%s), want held", s, attackReport(p, "ATK-004"))
	}
	found := false
	for _, w := range p.Warnings {
		found = found || strings.Contains(w.What, "column order of public.customers")
	}
	if !found {
		t.Fatalf("no column-order warning: %+v", p.Warnings)
	}
}

// A-AC10: a touched object outside the comparison model is inconclusive and listed in not_checked.
func TestATK004_OutsideModelAmber(t *testing.T) {
	v := lt + "ALTER TABLE customers RENAME COLUMN name TO full_name;\nCOMMENT ON COLUMN customers.full_name IS 'renamed';\n"
	u := lt + "ALTER TABLE customers RENAME COLUMN full_name TO name;\n"
	p := rehearseWithUndo(t, golden.TestOptions, "V8__comment.sql", v, &rehearse.File{Name: "U8__comment.sql", SQL: u})
	if s := attackStatus(p, "ATK-004"); s != proof.AttackInconclusive {
		t.Fatalf("ATK-004 = %s, want inconclusive", s)
	}
	listed := false
	for _, n := range p.NotChecked {
		listed = listed || strings.Contains(n.What, "COMMENT ON")
	}
	if !listed || p.Verdict == proof.VerdictGreen {
		t.Fatalf("not_checked %+v, verdict %s", p.NotChecked, p.Verdict)
	}
}

// A-AC11: U that does not restore the schema is broke; values lost by a drop are broke; no U is inconclusive.
func TestATK004_BrokenOrMissingDown(t *testing.T) {
	p := rehearseWithUndo(t, golden.TestOptions, "V9__rename.sql", lt+"ALTER TABLE customers RENAME COLUMN name TO full_name;\n",
		&rehearse.File{Name: "U9__noop.sql", SQL: "SELECT 1;\n"})
	if s := attackStatus(p, "ATK-004"); s != proof.AttackBroke || !strings.Contains(attackReport(p, "ATK-004"), "schema diff") {
		t.Fatalf("U that leaves the rename: ATK-004 = %s (%s), want broke on the schema diff", s, attackReport(p, "ATK-004"))
	}
	p = rehearseWithUndo(t, golden.TestOptions, "V9__drop.sql", lt+"ALTER TABLE customers DROP COLUMN name;\n",
		&rehearse.File{Name: "U9__readd.sql", SQL: lt + "ALTER TABLE customers ADD COLUMN name text;\n"})
	if s := attackStatus(p, "ATK-004"); s != proof.AttackBroke || !strings.Contains(attackReport(p, "ATK-004"), "data differs") {
		t.Fatalf("re-added column without its values: ATK-004 = %s (%s), want broke on data", s, attackReport(p, "ATK-004"))
	}
	p = rehearseFile(t, golden.TestOptions, "V9__nodown.sql", lt+"ALTER TABLE customers RENAME COLUMN name TO full_name;\n")
	if s := attackStatus(p, "ATK-004"); s != proof.AttackInconclusive || !strings.Contains(attackReport(p, "ATK-004"), "no_down_migration") {
		t.Fatalf("no U: ATK-004 = %s (%s), want inconclusive no_down_migration", s, attackReport(p, "ATK-004"))
	}
}

// R-AC16d: a pure RENAME COLUMN keeps the column identity: checksums equal, data_preserved held.
func TestChecksum_RenameEqual(t *testing.T) {
	p := rehearseFile(t, golden.TestOptions, "V10__rename.sql", lt+"ALTER TABLE customers RENAME COLUMN name TO full_name;\n")
	if inv := invariant(p, "data_preserved.public.customers"); inv.Status != proof.StatusHeld {
		t.Fatalf("data_preserved = %+v, want held after a pure rename", inv)
	}
}

// R-AC16b: a populated column dropped and re-added is never held: broken when
// values are lost, unobserved (amber, unverified_column_change) when restored.
func TestCorrectness_DropRecreateColumnNeverHeld(t *testing.T) {
	lost := rehearseFile(t, golden.TestOptions, "V11__drop.sql",
		"-- pgairlock:no-transaction\n"+lt+"ALTER TABLE customers DROP COLUMN name;\nALTER TABLE customers ADD COLUMN name text;\n")
	if inv := invariant(lost, "data_preserved.public.customers"); inv.Status != proof.StatusBroken {
		t.Fatalf("values lost: data_preserved = %+v, want broken", inv)
	}
	restored := rehearseFile(t, golden.TestOptions, "V12__roundtrip.sql", "-- pgairlock:no-transaction\n"+lt+
		"ALTER TABLE customers ADD COLUMN keep text;\nUPDATE customers SET keep = name;\nALTER TABLE customers DROP COLUMN name;\n"+
		"ALTER TABLE customers ADD COLUMN name text;\nUPDATE customers SET name = keep;\nALTER TABLE customers DROP COLUMN keep;\n")
	inv := invariant(restored, "data_preserved.public.customers")
	if inv.Status == proof.StatusHeld {
		t.Fatal("values restored into a recreated column must not be held")
	}
	found := false
	for _, o := range restored.Observations {
		found = found || (o.Type == "unverified_column_change" && o.Error != "")
	}
	if !found || restored.Verdict == proof.VerdictGreen {
		t.Fatalf("want an unverified_column_change observation and a non-green proof (verdict %s)", restored.Verdict)
	}
}

// R-AC20 (security): identifiers that contain ", ;, -- and a newline are
// quoted in every engine statement. The engine's statement log contains only
// single, parseable statements (no injected statement), and table x survives
// the engine's work before and during the migration.
func TestEngineSQL_IdentifierInjection(t *testing.T) {
	a := admin(t, golden.TestOptions)
	ctx := context.Background()
	const tmpl = "pgairlock_golden_it_weird"
	weirdTable := "we\"ird; DROP TABLE x --\n"
	weirdCol := "co\"l; DROP TABLE x --"
	qt := pgx.Identifier{"public", weirdTable}.Sanitize()
	qc := pgx.Identifier{weirdCol}.Sanitize()
	_, _ = a.Exec(ctx, "ALTER DATABASE "+tmpl+" IS_TEMPLATE false")
	_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+tmpl)
	if _, err := a.Exec(ctx, "CREATE DATABASE "+tmpl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = a.Exec(ctx, "ALTER DATABASE "+tmpl+" IS_TEMPLATE false")
		_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+tmpl)
	})
	cfg := a.Config().Copy()
	cfg.Database = tmpl
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.PgConn().Exec(ctx, "CREATE TABLE public.x (id int); CREATE TABLE "+qt+" (id bigint PRIMARY KEY, "+qc+" text);"+
		"INSERT INTO "+qt+" SELECT g, 'v' || g FROM generate_series(0, 2000) g;").ReadAll(); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(ctx)
	if _, err := a.Exec(ctx, "ALTER DATABASE "+tmpl+" IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}

	var log []string
	check := "DO $$ BEGIN IF to_regclass('public.x') IS NULL THEN RAISE EXCEPTION 'table x was dropped'; END IF; END $$"
	newCol := pgx.Identifier{"n\"ew; DROP TABLE x --"}.Sanitize()
	migration := "-- pgairlock:no-transaction\n" + lt + check + ";\nALTER TABLE " + qt + " ADD COLUMN " + newCol + " text;\n" + check + ";\n"
	res, err := rehearse.Run(ctx, rehearse.Options{Admin: a, Roles: roles(t, a), Template: tmpl, ChangeID: "CR-1",
		Forward: rehearse.File{Name: "V20__weird.sql", SQL: migration}, HoldMS: 1000,
		StatementLog: func(sql string) { log = append(log, sql) }})
	if err != nil {
		t.Fatal(err)
	}
	p := res.Proof
	for _, tr := range p.Trials {
		if !tr.MigrationCompleted {
			t.Fatalf("%s trial: %s (an engine statement broke out of its quotes?)", tr.Kind, tr.MigrationError)
		}
	}
	for _, id := range []string{"rows_preserved.public." + weirdTable, "data_preserved.public." + weirdTable} {
		if inv := invariant(p, id); inv.Status != proof.StatusHeld {
			t.Fatalf("%q = %+v: counts and checksums must work on quoted names", id, inv)
		}
	}
	if len(log) < 10 {
		t.Fatalf("statement log has %d entries; tracing is not wired", len(log))
	}
	sawWeird := false
	for _, sql := range log {
		f := parse.ParseFile("log.sql", sql)
		if len(f.Statements) != 1 || f.Statements[0].Err != "" {
			t.Fatalf("engine statement is not exactly one parseable statement (%d): %q", len(f.Statements), sql)
		}
		if k := f.Statements[0].Kind; k == parse.KindDrop {
			t.Fatalf("engine sent a DROP: %q", sql)
		}
		sawWeird = sawWeird || strings.Contains(sql, `we""ird`)
	}
	if !sawWeird {
		t.Fatal("no engine statement referenced the weird table: the test did not exercise quoting")
	}
}

// R-AC3g on the rehearse pipeline: a rehearsal step that lasts longer than
// takeover_wait keeps its lease (it heartbeats every TTL/3), a second worker
// waits and never takes over, and gets the lease only after the rehearsal
// released it.
func TestRehearse_LongStepKeepsItsLease(t *testing.T) {
	a := admin(t, golden.TestOptions)
	ctx := context.Background()
	ac := a.Config()
	tune := func(c *clone.Config) {
		c.TTL, c.TakeoverWait = 900*time.Millisecond, 1200*time.Millisecond
	}
	migration := "-- pgairlock:no-transaction\n" + lt + "DO $$ BEGIN PERFORM pg_sleep(3); END $$;\nALTER TABLE customers ADD COLUMN segment text;\n"

	started := make(chan struct{})
	var w2Acquired time.Time
	var w2Err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-started
		time.Sleep(700 * time.Millisecond) // the rehearsal holds the lease by now
		cfg := clone.Config{Server: fmt.Sprintf("%s:%d", ac.Host, ac.Port), Holder: "w2",
			Connect: func(ctx context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(ctx, ac.Copy()) },
			TTL:     900 * time.Millisecond, TakeoverWait: 1200 * time.Millisecond, WaitTimeout: 2 * time.Minute}
		w2Err = clone.WithLease(ctx, cfg, func(context.Context, *clone.Lease) error {
			w2Acquired = time.Now()
			return nil
		})
	}()
	close(started)
	res, err := rehearse.Run(ctx, rehearse.Options{Admin: a, Roles: roles(t, a), Template: golden.TestTemplate, ChangeID: "CR-1",
		Forward: rehearse.File{Name: "V30__long.sql", SQL: migration}, HoldMS: 1000, Lease: tune})
	finished := time.Now()
	if err != nil {
		t.Fatalf("rehearsal lost its lease or failed: %v", err)
	}
	<-done
	if w2Err != nil {
		t.Fatalf("second worker: %v", w2Err)
	}
	if w2Acquired.Before(finished.Add(-200 * time.Millisecond)) {
		t.Fatalf("second worker took the lease at %v, before the rehearsal finished at %v", w2Acquired, finished)
	}
	for _, tr := range res.Proof.Trials {
		if !tr.MigrationCompleted {
			t.Fatalf("%s trial did not complete: %s", tr.Kind, tr.MigrationError)
		}
	}
}

func outcome(t *testing.T, p proof.Proof, trial int) (planned, executed float64, state string) {
	t.Helper()
	byID := map[string]proof.Observation{}
	for _, o := range p.Observations {
		byID[o.ID] = o
	}
	for _, id := range p.Trials[trial].ObservationIDs {
		o := byID[id]
		v, _ := strconv.ParseFloat(o.Value.String(), 64)
		switch o.Type {
		case proof.ObsMigrationPlanned:
			planned = v
		case proof.ObsMigrationExecuted:
			executed = v
		case proof.ObsMigrationSQLState:
			state = o.Subject
		}
	}
	return
}

// #69: migration_completed is backed by observations, and a proof whose flag
// contradicts them is red.
func TestRehearse_MigrationOutcomeObserved(t *testing.T) {
	ok := rehearseFile(t, golden.TestOptions, "V40__ok.sql", lt+"ALTER TABLE customer_interactions ADD COLUMN note text;\n")
	for i := range ok.Trials {
		if pl, ex, st := outcome(t, ok, i); pl != 2 || ex != 2 || st != proof.SQLStateSuccess {
			t.Fatalf("trial %d outcome = %v/%v/%s, want 2/2/00000", i, ex, pl, st)
		}
	}
	tampered := ok
	tampered.Trials = append([]proof.Trial(nil), ok.Trials...)
	tampered.Trials[0].MigrationCompleted = false
	if v, why := proof.Evaluate(tampered); v != proof.VerdictRed || !strings.Contains(strings.Join(why, "\n"), "claims the migration did not complete") {
		t.Fatalf("flag flipped to false: %s %v", v, why)
	}

	bad := rehearseFile(t, golden.TestOptions, "V41__fail.sql", "-- pgairlock:no-transaction\n"+lt+"ALTER TABLE customers ADD COLUMN segment text;\nALTER TABLE nope ADD COLUMN x int;\n")
	if pl, ex, st := outcome(t, bad, 0); pl != 3 || ex != 2 || st != "42P01" {
		t.Fatalf("failing statement 3: outcome = %v of %v, %s; want 2 of 3, 42P01", ex, pl, st)
	}
	forged := bad
	forged.Trials = append([]proof.Trial(nil), bad.Trials...)
	for i := range forged.Trials {
		forged.Trials[i].MigrationCompleted, forged.Trials[i].MigrationError = true, ""
	}
	if v, why := proof.Evaluate(forged); v != proof.VerdictRed || !strings.Contains(strings.Join(why, "\n"), "claims the migration completed") {
		t.Fatalf("flag forged to true: %s %v", v, why)
	}
}

// R-AC14: a declared column_changed backfill excludes that column from
// data_preserved; every other column must still match. Undeclared, the same
// backfill breaks data_preserved.
func TestCorrectness_DeclaredColumnChanged(t *testing.T) {
	const sql = lt + "ALTER TABLE customers ADD COLUMN note text;\nUPDATE customers SET name = upper(name);\n"
	const id = "data_preserved.public.customers"
	if inv := invariant(rehearseFile(t, golden.TestOptions, "V20__backfill.sql", sql), id); inv.Status != proof.StatusBroken {
		t.Fatalf("undeclared backfill: %s = %+v, want broken", id, inv)
	}
	decl := proof.Transformation{Kind: proof.ColumnChanged, Table: "public.customers", Column: "name"}
	p := rehearseDeclared(t, golden.TestOptions, "V20__backfill.sql", sql, decl)
	if inv := invariant(p, id); inv.Status != proof.StatusHeld {
		t.Fatalf("declared backfill: %s = %+v, want held\n%s", id, inv, reasonsOf(p))
	}
	listed := false
	for _, nc := range p.NotChecked {
		listed = listed || nc.What == "column public.customers.name"
	}
	if !listed {
		t.Fatalf("the excluded column must be listed in not_checked: %+v", p.NotChecked)
	}
	// Declaring one column does not excuse a change to another.
	other := lt + "ALTER TABLE customers ADD COLUMN note text;\nUPDATE customers SET name = upper(name), created_at = created_at + interval '1 day';\n"
	if inv := invariant(rehearseDeclared(t, golden.TestOptions, "V21__backfill.sql", other, decl), id); inv.Status != proof.StatusBroken {
		t.Fatalf("change outside the declared column: %s = %+v, want broken", id, inv)
	}
}

// R-AC15: a migration that deletes rows breaks rows_preserved unless the
// change request declares exactly that row_count_delta; any other declared
// delta breaks it too.
func TestCorrectness_DeclaredRowCountDelta(t *testing.T) {
	const sql = lt + "ALTER TABLE customer_interactions ADD COLUMN note text;\nDELETE FROM customer_interactions WHERE id BETWEEN 1 AND 10;\n"
	const id = "rows_preserved.public.customer_interactions"
	decl := func(d int64) proof.Transformation {
		return proof.Transformation{Kind: proof.RowCountDelta, Table: "public.customer_interactions", Delta: &d}
	}
	if inv := invariant(rehearseFile(t, golden.TestOptions, "V22__delete.sql", sql), id); inv.Status != proof.StatusBroken {
		t.Fatalf("undeclared delete: %s = %+v, want broken", id, inv)
	}
	p := rehearseDeclared(t, golden.TestOptions, "V22__delete.sql", sql, decl(-10))
	if inv := invariant(p, id); inv.Status != proof.StatusHeld {
		t.Fatalf("declared delta -10: %s = %+v, want held\n%s", id, inv, reasonsOf(p))
	}
	// The declared delta changes the table's data, so data_preserved is not
	// compared for it: listed in not_checked, never broken, never held.
	const dataID = "data_preserved.public.customer_interactions"
	if inv := invariant(p, dataID); inv.Status == proof.StatusBroken || inv.Status == proof.StatusHeld {
		t.Fatalf("declared delta: %s = %+v, want neither broken nor held", dataID, inv)
	}
	if p.Verdict != proof.VerdictAmber {
		t.Fatalf("declared delta: verdict %s, want amber\n%s", p.Verdict, reasonsOf(p))
	}
	listed := false
	for _, nc := range p.NotChecked {
		if strings.Contains(nc.Why, "not supported") && strings.Contains(nc.Why, "row_count_delta") {
			t.Fatalf("row_count_delta is supported; not_checked must not say otherwise: %+v", nc)
		}
		listed = listed || (nc.What == "data of public.customer_interactions" && strings.Contains(nc.Why, "declared row_count_delta"))
	}
	if !listed {
		t.Fatalf("the uncompared table must be listed in not_checked: %+v", p.NotChecked)
	}
	wrong := rehearseDeclared(t, golden.TestOptions, "V22__delete.sql", sql, decl(-9))
	if inv := invariant(wrong, id); inv.Status != proof.StatusBroken || wrong.Verdict != proof.VerdictRed {
		t.Fatalf("declared delta -9 for 10 deleted rows: %s = %+v, verdict %s, want broken and red", id, inv, wrong.Verdict)
	}
}
