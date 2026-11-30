//go:build integration

package load_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/load"
	"github.com/pgairlock/pgairlock/pkg/engine/workload"
)

func TestMain(m *testing.M) { labtest.Main(m) }

// env connects as the admin (for pg_stat_activity only) and returns the
// replay config: a least-privilege test probe role, never the admin.
func env(t *testing.T) (*pgx.Conn, *pgx.ConnConfig) {
	t.Helper()
	ctx := context.Background()
	a, err := pgx.Connect(ctx, labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(ctx) })
	roles, _ := labtest.Roles(t, a)
	cfg := a.Config().Copy()
	cfg.User, cfg.Password = roles.Probe.User, roles.Probe.Password
	return a, cfg
}

// sessions counts the replay's backends of role user.
func sessions(t *testing.T, a *pgx.Conn, user string) int {
	t.Helper()
	var n int
	if err := a.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE application_name = $1 AND usename = $2`, load.AppName, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func wl(qps, conc int, mix ...workload.Query) workload.Config {
	return workload.Config{Seed: 42, OfferedQPS: qps, Concurrency: conc, HotTables: []string{"x"}, Mix: mix}
}

var gen = []workload.Parameter{{Generator: "uniform_int", Min: 1, Max: 1000}}

// A replay runs the mix open-loop at the offered rate on capped workers, as
// the role it was given, and leaves no session behind.
func TestReplayRunsCappedAndCleansUp(t *testing.T) {
	a, cfg := env(t)
	w := wl(200, 100,
		workload.Query{Name: "a", SQL: "SELECT $1::bigint", Weight: 75, Params: gen},
		workload.Query{Name: "b", SQL: "SELECT $1::bigint + 1", Weight: 25, Params: gen})
	r, err := load.Start(context.Background(), cfg, w, load.Options{MaxConcurrency: 3})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if n := sessions(t, a, cfg.User); n != 3 {
		t.Errorf("%d replay sessions as %s, want the capped 3", n, cfg.User)
	}
	r.Mark()
	time.Sleep(500 * time.Millisecond)
	res := r.Stop()
	if res.Concurrency != 3 || res.QPS != 200 {
		t.Fatalf("effective %d workers %d qps", res.Concurrency, res.QPS)
	}
	if q := res.CompletedQPS(); q < 150 || q > 210 {
		t.Errorf("completed %.1f qps, want about the offered 200", q)
	}
	for _, s := range res.Stats {
		if s.Finished == 0 || s.Succeeded != s.Finished || s.P99 <= 0 || s.P50 > s.P99 {
			t.Errorf("%s/%s: %+v", s.Query, s.Phase, s)
		}
	}
	if n := sessions(t, a, cfg.User); n != 0 {
		t.Fatalf("%d replay sessions left after Stop", n)
	}
}

// statement_timeout ends a slow query on the server; the error is counted by SQLSTATE.
func TestReplayTimeoutsByState(t *testing.T) {
	_, cfg := env(t)
	w := wl(50, 4, workload.Query{Name: "slow", SQL: "SELECT pg_sleep(0.2)", Weight: 100})
	r, err := load.Start(context.Background(), cfg, w, load.Options{Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	s := r.Stop().Stats[0]
	if s.Errors["57014"] == 0 || s.Succeeded != 0 || s.Errors["57014"] != s.Finished {
		t.Fatalf("%+v, want every finished query a 57014 timeout", s)
	}
}

// Cancelling the context stops the replay promptly, cancels the running
// statements on the server and closes every connection.
func TestReplayContextCancel(t *testing.T) {
	a, cfg := env(t)
	ctx, cancel := context.WithCancel(context.Background())
	w := wl(100, 4, workload.Query{Name: "sleep", SQL: "SELECT pg_sleep(30)", Weight: 100})
	r, err := load.Start(ctx, cfg, w, load.Options{Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	cancel()
	begin := time.Now()
	res := r.Stop()
	if d := time.Since(begin); d > 5*time.Second {
		t.Fatalf("Stop took %v after cancel", d)
	}
	if res.Stats[0].Scheduled == 0 {
		t.Fatal("nothing scheduled")
	}
	if n := sessions(t, a, cfg.User); n != 0 {
		t.Fatalf("%d replay sessions left after Stop", n)
	}
}

// End is taken after in-flight queries drained, so every counted
// completion lies inside [Start, End] and CompletedQPS is consistent.
func TestReplayEndAfterDrain(t *testing.T) {
	_, cfg := env(t)
	w := wl(50, 2, workload.Query{Name: "slow", SQL: "SELECT pg_sleep(0.3)", Weight: 100})
	r, err := load.Start(context.Background(), cfg, w, load.Options{})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	res := r.Stop()
	s := res.Stats[0]
	if s.Succeeded == 0 {
		t.Fatalf("no query finished: %+v", s)
	}
	if span := res.End.Sub(res.Start); span < 300*time.Millisecond {
		t.Fatalf("End %v after Start, before the 300 ms queries it counts finished", span)
	}
	if want := float64(s.Succeeded) / res.End.Sub(res.Start).Seconds(); res.CompletedQPS() != want {
		t.Fatalf("completed qps %v, want %v", res.CompletedQPS(), want)
	}
}

// A failed connection fails Start without leaving the others open.
func TestReplayConnectFailure(t *testing.T) {
	a, cfg := env(t)
	bad := cfg.Copy()
	bad.Database = "pgairlock_no_such_db"
	if _, err := load.Start(context.Background(), bad, wl(10, 2, workload.Query{Name: "q", SQL: "SELECT 1", Weight: 100}), load.Options{}); err == nil {
		t.Fatal("Start succeeded on a missing database")
	}
	if n := sessions(t, a, cfg.User); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

// A connection left inside a transaction (here an explicit batch cut short by
// statement_timeout; workload.Load rejects such templates, Start does not
// re-check) is rolled back before its next query, so no later query fails
// with 25P02 (in_failed_sql_transaction).
func TestReplayConnectionUsableAfterAbortedTransaction(t *testing.T) {
	_, cfg := env(t)
	w := wl(100, 1,
		workload.Query{Name: "batch", SQL: "BEGIN; SELECT pg_sleep(0.2); COMMIT", Weight: 50},
		workload.Query{Name: "plain", SQL: "SELECT 1", Weight: 50})
	r, err := load.Start(context.Background(), cfg, w, load.Options{Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	res := r.Stop()
	for _, s := range res.Stats {
		if s.Errors["25P02"] != 0 {
			t.Fatalf("%s/%s: %+v, a query ran on an aborted transaction", s.Query, s.Phase, s)
		}
		if s.Phase != load.Baseline {
			continue
		}
		if s.Query == "plain" && s.Succeeded == 0 {
			t.Fatalf("plain: %+v, want successes", s)
		}
		if s.Query == "batch" && s.Errors["57014"] == 0 {
			t.Fatalf("batch: %+v, want statement timeouts", s)
		}
	}
}
