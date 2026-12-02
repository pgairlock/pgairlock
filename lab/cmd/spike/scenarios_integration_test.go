//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

// Scenario tests run the real spike scenarios on fresh clones of the small
// test template (100k rows) and assert the separations the spike reports.

const itBaseline, itTail = 300 * time.Millisecond, 300 * time.Millisecond

func scenarioByID(t *testing.T, id string) scenario {
	t.Helper()
	for _, s := range scenarios {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no scenario %s", id)
	return scenario{}
}

func adminConn(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := labtest.DSN(t)
	ctx := context.Background()
	a, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(ctx) })
	if err := golden.EnsureTestTemplate(ctx, a); err != nil {
		t.Fatal(err)
	}
	return a
}

// runID makes every clone name of this test run unique, so tests never touch
// a database another run (or anyone else) created.
var runID = func() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}()

// uniqPrefix returns a clone name prefix (after clone.Prefix) unique to this
// run and fails if any database already uses it. Runs under it drop only the
// clones they created.
func uniqPrefix(t *testing.T, a *pgx.Conn, base string) string {
	t.Helper()
	p := "it_" + runID + "_" + base + "_"
	left, err := clone.Leftovers(context.Background(), a, clone.Prefix+p)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Fatalf("name collision: %v already exist", left)
	}
	return p
}

// runSteps surfaces a failing statement as an error (and stops), and the run is incomplete.
func TestRunStepsSurfacesSQLError(t *testing.T) {
	a := adminConn(t)
	bad := scenario{ID: "TBAD", Title: "duplicate column", Expect: Expect{Steps: 2},
		Run: func(ctx context.Context, e env) ([]Step, *Sync, error) {
			return runSteps(ctx, e, "ALTER TABLE customers ADD COLUMN name text", "SELECT 1")
		}}
	rep := Report{}
	rr, _ := runOne(context.Background(), a, golden.TestTemplate, clone.Prefix+uniqPrefix(t, a, "tbad"), bad, 1, env{}, itBaseline, itTail, &rep)
	if !strings.Contains(rr.Error, "42701") {
		t.Fatalf("run error %q, want the SQL error (42701 duplicate_column) surfaced", rr.Error)
	}
	if len(rr.Steps) != 1 || rr.Complete {
		t.Fatalf("steps=%d complete=%v: must stop at the failing step and be incomplete", len(rr.Steps), rr.Complete)
	}
}

// A clone that cannot be dropped is a run error, makes the run incomplete and
// makes run() return an error (exit code 1). An open connection no longer blocks
// the drop (WITH (FORCE)), so the scenario replaces the clone with a database of
// the same name: the drop refuses it (clone_not_lease_holder, OID mismatch).
func TestDropFailurePropagatesToRunErrorAndExitCode(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	var cloneName string
	replacing := scenario{ID: "TBLOCK", Title: "replaces the clone with a same-named database", Expect: Expect{Steps: 0},
		Run: func(ctx context.Context, e env) ([]Step, *Sync, error) {
			cloneName = e.cfg.Database
			cfg := e.cfg.Copy()
			cfg.Database = "postgres"
			c, err := pgx.ConnectConfig(ctx, cfg)
			if err != nil {
				return nil, nil, err
			}
			defer c.Close(ctx)
			ident := pgx.Identifier{cloneName}.Sanitize()
			if _, err := c.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
				return nil, nil, err
			}
			_, err = c.Exec(ctx, "CREATE DATABASE "+ident)
			return nil, nil, err
		}}
	prefix := uniqPrefix(t, a, "tblock")
	scenarios = append(scenarios, replacing)
	t.Cleanup(func() {
		scenarios = scenarios[:len(scenarios)-1]
		if cloneName != "" {
			// The replacement is not ours to Drop (by design); remove it directly.
			if _, err := a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{cloneName}.Sanitize()+" WITH (FORCE)"); err != nil {
				t.Errorf("cleanup drop: %v", err)
			}
		}
	})

	out := t.TempDir() + "/r.json"
	err := run(ctx, a, options{template: golden.TestTemplate, runs: 1, only: []string{"TBLOCK"}, baseline: itBaseline, tail: itTail, out: out, prefix: prefix})
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("run() = %v, want an error so the command exits non-zero", err)
	}
	b, rerr := os.ReadFile(out)
	if rerr != nil {
		t.Fatal(rerr)
	}
	var rep Report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Runs) != 1 || rep.Runs[0].Complete || !strings.Contains(rep.Runs[0].Error, "drop clone") || !strings.Contains(rep.Runs[0].Error, "clone_not_lease_holder") {
		t.Fatalf("run result %+v: want incomplete with the drop refusal (clone_not_lease_holder) as run error", rep.Runs)
	}
}

// A session still connected to the clone (as in the CI flake, SQLSTATE 55006)
// does not make the run fail: the drop ends it.
func TestOpenConnectionDoesNotBlockDrop(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	var blocker *pgx.Conn
	blocking := scenario{ID: "TOPEN", Title: "keeps a connection to the clone", Expect: Expect{Steps: 0},
		Run: func(ctx context.Context, e env) ([]Step, *Sync, error) {
			c, err := pgx.ConnectConfig(ctx, e.cfg)
			blocker = c
			return nil, nil, err
		}}
	prefix := uniqPrefix(t, a, "topen")
	scenarios = append(scenarios, blocking)
	t.Cleanup(func() {
		scenarios = scenarios[:len(scenarios)-1]
		if blocker != nil {
			_ = blocker.Close(ctx)
		}
	})
	out := t.TempDir() + "/r.json"
	if err := run(ctx, a, options{template: golden.TestTemplate, runs: 1, only: []string{"TOPEN"}, baseline: itBaseline, tail: itTail, out: out, prefix: prefix}); err != nil {
		t.Fatalf("run() with an open connection to the clone: %v", err)
	}
}

// Review round 3, finding 2: on an early return (here: the observer fails),
// convoy must stop the DDL goroutine and wait for it before closing the
// migration session, so the session is never used concurrently (run with -race)
// and no DDL is left running.
func TestConvoyEarlyReturnWaitsForDDL(t *testing.T) {
	a := adminConn(t)
	ctx := context.Background()
	name := clone.Prefix + uniqPrefix(t, a, "convoy") + "early"
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := clone.Drop(ctx, a, name); err != nil {
			t.Errorf("drop: %v", err)
		}
	})
	cfg := a.Config().Copy()
	cfg.Database = name
	broken, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	_ = broken.Close(ctx) // every observer query fails at once

	// The claim is "returns early instead of waiting for the hold": with a
	// hold far longer than any setup or cancellation, a return within half of
	// it proves the early return without timing the host (a slow shared runner
	// took over the former 2 s bound against a 3 s hold).
	const hold = 20 * time.Second
	start := time.Now()
	_, _, err = convoy(ctx, env{cfg: cfg, observer: broken, hold: hold}, "")
	if err == nil || !strings.Contains(err.Error(), "observe") {
		t.Fatalf("err = %v, want the observer error", err)
	}
	took := time.Since(start)
	t.Logf("early return took %v (hold %v)", took, hold)
	if took >= hold/2 {
		t.Fatalf("early return took %v: it waited for the %v hold instead of cancelling the DDL", took, hold)
	}
	// Only client backends count: a fresh clone can get an autovacuum worker
	// (backend_type 'autovacuum worker'), which is not convoy's. A client
	// backend exits asynchronously after its connection closes, so the check
	// polls, bounded, instead of reading pg_stat_activity once.
	var active string
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err := a.QueryRow(ctx, `SELECT coalesce(string_agg(pid || ' ' || state || ': ' || left(query, 60), '; '), '')
			FROM pg_stat_activity WHERE datname = $1 AND backend_type = 'client backend' AND state <> 'idle'`, name).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active == "" || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if active != "" {
		t.Fatalf("client backends still active on the clone 2s after convoy returned: %s", active)
	}
	// The cancelled DDL must not have completed once session H let go.
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	var added bool
	if err := c.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'customer_interactions' AND column_name = 'note')`).Scan(&added); err != nil {
		t.Fatal(err)
	}
	if added {
		t.Fatal("the cancelled ADD COLUMN completed on the clone after convoy returned")
	}
}
