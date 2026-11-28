//go:build integration

package rehearse_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

func TestMain(m *testing.M) { labtest.Main(m) }

func admin(t *testing.T, opts golden.Options) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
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

func rehearseFile(t *testing.T, opts golden.Options, name, sql string) proof.Proof {
	t.Helper()
	a := admin(t, opts)
	res, err := rehearse.Run(context.Background(), rehearse.Options{
		Admin: a, Template: opts.Database, ChangeID: "CR-1", FixtureSeed: int64(opts.Seed),
		Forward:    rehearse.File{Name: name, SQL: sql},
		HoldMS:     1500,
		OldQueries: []attack.Query{{ID: "q001", SQL: "SELECT id, name FROM customers WHERE id = 0"}},
	})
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

// R-AC6: a plain CREATE INDEX on the 1M-row table breaks the write budget.
func TestRehearse_PlainIndexIsRed(t *testing.T) {
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "CREATE INDEX ON customer_interactions (kind);\n")
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s, want red:\n%s", p.Verdict, reasonsOf(p))
	}
	if inv := invariant(p, "write_stall_budget.public.customer_interactions"); inv.Status != proof.StatusBroken {
		t.Fatalf("write budget invariant %+v, want broken", inv)
	}
	if inv := invariant(p, "rows_preserved.public.customer_interactions"); inv.Status != proof.StatusHeld {
		t.Fatalf("rows_preserved %+v", inv)
	}
	if attackStatus(p, "ATK-005b") != proof.AttackBroke {
		t.Fatalf("ATK-005b = %s, want broke", attackStatus(p, "ATK-005b"))
	}
}

// R-AC7: CONCURRENTLY in a no-transaction file holds the write budget. The
// proof is amber, not green: ATK-003 is required for CIC and not shipped yet
// (spec: its absence makes a CIC change amber, never green).
func TestRehearse_ConcurrentIndexNotRed(t *testing.T) {
	p := rehearseFile(t, golden.ScenarioOptions, "V2__idx.sql", "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY ON customer_interactions (kind);\n")
	if p.Verdict != proof.VerdictAmber {
		t.Fatalf("verdict %s, want amber:\n%s", p.Verdict, reasonsOf(p))
	}
	if r := reasonsOf(p); !strings.Contains(r, "requires attack ATK-003, which was not run") {
		t.Fatalf("amber must come from the missing ATK-003, got:\n%s", r)
	}
	if inv := invariant(p, "write_stall_budget.public.customer_interactions"); inv.Status != proof.StatusHeld {
		t.Fatalf("write budget %+v, want held", inv)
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
