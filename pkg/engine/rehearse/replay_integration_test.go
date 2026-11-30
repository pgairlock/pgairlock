//go:build integration

package rehearse_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/load"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// replayObs indexes the performance trial's workload replay observations by type and subject.
func replayObs(t *testing.T, p proof.Proof) map[string]map[string]float64 {
	t.Helper()
	perf := map[string]bool{}
	for _, tr := range p.Trials {
		if tr.Kind == proof.TrialPerformance {
			for _, id := range tr.ObservationIDs {
				perf[id] = true
			}
		}
	}
	out := map[string]map[string]float64{}
	for _, o := range p.Observations {
		if !strings.HasPrefix(o.Type, "workload_") || o.Type == "workload_kind" {
			continue
		}
		if !perf[o.ID] {
			t.Fatalf("replay observation outside the performance trial: %+v", o)
		}
		if o.Error != "" || o.Value == nil {
			t.Fatalf("replay observation must be a plain value (it never changes the verdict): %+v", o)
		}
		v, err := strconv.ParseFloat(o.Value.String(), 64)
		if err != nil {
			t.Fatal(err)
		}
		if out[o.Type] == nil {
			out[o.Type] = map[string]float64{}
		}
		out[o.Type][o.Subject] = v
	}
	return out
}

func replayNotChecked(t *testing.T, p proof.Proof, sha string) {
	t.Helper()
	found := false
	for _, nc := range p.NotChecked {
		if strings.Contains(nc.What, "not replayed") || nc.What == "application workload replay (not run in v0.1)" {
			t.Fatalf("a replayed workload still says it was not replayed: %+v", nc)
		}
		found = found || (strings.Contains(nc.What, sha) && strings.Contains(nc.What, "replayed") &&
			strings.Contains(nc.Why, "production data") && strings.Contains(nc.Why, "concurrency"))
	}
	if !found {
		t.Fatalf("not_checked lacks the replayed-workload entry: %+v", p.NotChecked)
	}
}

// T4/T18: a rehearsal with lab/workload.yaml replays the declared mix during
// the performance trial: completed QPS > 0, error counts and latency
// percentiles per query for baseline and migration window, the trial's QPS
// from the replay, honest not_checked, and no replay session left behind.
func TestRehearse_DeclaredWorkloadIsReplayed(t *testing.T) {
	wl, err := workload.Load("../../../lab/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a := admin(t, golden.TestOptions)
	ro := roles(t, a)
	p := rehearseOptions(t, rehearse.Options{Admin: a, Roles: ro, Template: golden.TestOptions.Database, ChangeID: "CR-4196", FixtureSeed: int64(golden.TestOptions.Seed),
		Forward: rehearse.File{Name: "V4196__wl.sql", SQL: "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN wl_replay text;\n"}, HoldMS: 1500, Workload: &wl})
	obs := replayObs(t, p)
	if q := obs["workload_completed_qps"]["replay"]; q <= 0 {
		t.Fatalf("completed qps %v: %+v", q, obs)
	}
	if q := obs["workload_offered_qps"]["replay"]; q != 100 {
		t.Fatalf("offered qps %v, want 100", q)
	}
	for _, q := range []string{"read_customer", "write_customer"} {
		for _, ph := range []string{"baseline", "migration"} {
			s := q + "@" + ph
			if _, ok := obs["workload_queries"][s]; !ok {
				t.Fatalf("no workload_queries for %s: %+v", s, obs["workload_queries"])
			}
			if _, ok := obs["workload_errors"][s]; !ok {
				t.Fatalf("no workload_errors total for %s: %+v", s, obs["workload_errors"])
			}
		}
		for _, typ := range []string{"workload_latency_p50_ms", "workload_latency_p95_ms", "workload_latency_p99_ms"} {
			if v, ok := obs[typ][q+"@baseline"]; !ok || v <= 0 {
				t.Fatalf("%s %s@baseline = %v (present %v)", typ, q, v, ok)
			}
		}
	}
	if obs["workload_queries"]["read_customer@baseline"] == 0 {
		t.Fatal("the baseline ran no reads")
	}
	for _, tr := range p.Trials {
		if tr.Kind == proof.TrialPerformance {
			if tr.OfferedQPS == nil || tr.OfferedQPS.String() != "100" || tr.CompletedQPS == nil || tr.CompletedQPS.String() == "0" {
				t.Fatalf("trial QPS %v / %v, want the replay's", tr.OfferedQPS, tr.CompletedQPS)
			}
		}
	}
	replayNotChecked(t, p, "sha256:"+wl.Sha())
	var n int
	if err := a.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE application_name = $1 AND usename = $2`, load.AppName, ro.Probe.User).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d replay sessions left (%v)", n, err)
	}
}

// R-AC6 under replay: a plain CREATE INDEX blocks the mix's writes, so
// writes scheduled in the migration window time out (57014) or wait far
// longer than in the baseline, while the verdict still comes from the probes.
func TestRehearse_ReplaySeesPlainIndexStall(t *testing.T) {
	wl := workload.Config{Seed: 7, OfferedQPS: 100, Concurrency: 4, HotTables: []string{"customer_interactions"}, Mix: []workload.Query{
		{Name: "read_interaction", SQL: "SELECT id, kind FROM customer_interactions WHERE id = $1", Weight: 50, Params: []workload.Parameter{{Generator: "uniform_int", Min: 1, Max: 1000000}}},
		{Name: "write_interaction", SQL: "UPDATE customer_interactions SET kind = kind WHERE id = $1", Weight: 50, Params: []workload.Parameter{{Generator: "uniform_int", Min: 1, Max: 1000000}}},
	}}
	a := admin(t, golden.ScenarioOptions)
	p := rehearseOptions(t, rehearse.Options{Admin: a, Roles: roles(t, a), Template: golden.ScenarioOptions.Database, ChangeID: "CR-4197", FixtureSeed: int64(golden.ScenarioOptions.Seed),
		Forward: rehearse.File{Name: "V4197__idx.sql", SQL: "CREATE INDEX ON customer_interactions (kind);\n"}, HoldMS: 1500, Workload: &wl,
		Replay: load.Options{Timeout: 100 * time.Millisecond}})
	if inv := invariant(p, "write_stall_budget.public.customer_interactions"); inv.Status != proof.StatusBroken {
		t.Fatalf("write budget %+v, want broken (stall budgets stay on the probes)", inv)
	}
	obs := replayObs(t, p)
	t.Logf("errors %v queries %v p99 %v", obs["workload_errors"], obs["workload_queries"], obs["workload_latency_p99_ms"])
	timeouts := obs["workload_errors"]["write_interaction@migration:57014"]
	slow := obs["workload_latency_p99_ms"]["write_interaction@migration"] >= 90 && obs["workload_latency_p99_ms"]["write_interaction@baseline"] < 90
	if timeouts == 0 && !slow {
		t.Fatalf("replayed writes did not see the stall: errors %v p99 %v", obs["workload_errors"], obs["workload_latency_p99_ms"])
	}
	if e := obs["workload_errors"]["read_interaction@migration"]; e != 0 {
		t.Fatalf("SHARE does not block reads, yet %v replayed reads failed", e)
	}
}

// An INSERT that leaves the bigserial id to its default calls nextval on the
// column's sequence: the replay grants the probe role the hot table's owned
// sequences too, so the inserts succeed instead of failing with 42501.
func TestRehearse_ReplayInsertUsesSerialDefault(t *testing.T) {
	wl := workload.Config{Seed: 11, OfferedQPS: 50, Concurrency: 2, HotTables: []string{"customer_interactions"}, Mix: []workload.Query{
		{Name: "insert_interaction", SQL: "INSERT INTO customer_interactions (customer_id, kind, occurred_at) VALUES ($1, 'wl_replay', now())", Weight: 100, Params: []workload.Parameter{{Generator: "uniform_int", Min: 1, Max: 10}}},
	}}
	a := admin(t, golden.TestOptions)
	p := rehearseOptions(t, rehearse.Options{Admin: a, Roles: roles(t, a), Template: golden.TestOptions.Database, ChangeID: "CR-4296", FixtureSeed: int64(golden.TestOptions.Seed),
		Forward: rehearse.File{Name: "V4296__seq.sql", SQL: "CREATE TABLE wl_replay_seq_probe (id int);\n"}, HoldMS: 500, Workload: &wl})
	obs := replayObs(t, p)
	t.Logf("errors %v queries %v", obs["workload_errors"], obs["workload_queries"])
	if n := obs["workload_queries"]["insert_interaction@baseline"]; n == 0 {
		t.Fatalf("no replayed inserts finished: %v", obs["workload_queries"])
	}
	for _, ph := range []string{"baseline", "migration"} {
		if e := obs["workload_errors"]["insert_interaction@"+ph]; e != 0 {
			t.Fatalf("%v replayed inserts failed in %s: %v", e, ph, obs["workload_errors"])
		}
	}
}
