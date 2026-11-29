//go:build integration

package rehearse_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
)

// exitChange returns a change id unique to this test run, so the clone prefix
// it implies (pgairlock_clone_cr<n>_) is never shared with another run.
func exitChange() string { return fmt.Sprintf("CR-%d", 700_000_000+rand.IntN(100_000_000)) }

// clonePrefix is the clone database prefix Run uses for changeID.
func clonePrefix(changeID string) string {
	return clone.Prefix + strings.ToLower(strings.ReplaceAll(changeID, "-", "")) + "_"
}

// assertNoClones fails if any database with the run's clone prefix remains.
func assertNoClones(t *testing.T, a *pgx.Conn, changeID string) {
	t.Helper()
	rows, err := a.Query(context.Background(),
		`SELECT datname FROM pg_database WHERE left(datname, length($1)) = $1 ORDER BY datname`, clonePrefix(changeID))
	if err != nil {
		t.Fatal(err)
	}
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("clone(s) of %s left behind: %v", changeID, left)
	}
}

func exitOptions(t *testing.T, a *pgx.Conn, changeID, sql string) rehearse.Options {
	opts := golden.TestOptions
	return rehearse.Options{
		Admin: a, Roles: roles(t, a), Template: opts.Database, ChangeID: changeID, FixtureSeed: int64(opts.Seed),
		Forward: rehearse.File{Name: "V1__exit.sql", SQL: sql},
	}
}

// Issue #17: whether a rehearsal succeeds, its migration fails, or it is
// interrupted (SIGINT cancels the context), no clone of the run remains.
func TestRehearse_ExitPathsLeaveNoClone(t *testing.T) {
	a := admin(t, golden.TestOptions)

	t.Run("success", func(t *testing.T) {
		id := exitChange()
		if _, err := rehearse.Run(context.Background(), exitOptions(t, a, id, "CREATE INDEX ON customers (name);")); err != nil {
			t.Fatalf("Run: %v", err)
		}
		assertNoClones(t, a, id)
	})

	t.Run("failing migration", func(t *testing.T) {
		id := exitChange()
		res, err := rehearse.Run(context.Background(), exitOptions(t, a, id, "ALTER TABLE customers ADD COLUMN x int NOT NULL DEFAULT 1/0;"))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(res.Proof.Trials) == 0 || res.Proof.Trials[0].MigrationCompleted {
			t.Fatalf("the migration was expected to fail: %+v", res.Proof.Trials)
		}
		assertNoClones(t, a, id)
	})

	t.Run("cancelled", func(t *testing.T) {
		id := exitChange()
		marker := strings.ToLower(id)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// Cancel (as SIGINT does) while the migration runs on a clone.
		watch, err := pgx.ConnectConfig(context.Background(), a.Config().Copy())
		if err != nil {
			t.Fatal(err)
		}
		defer watch.Close(context.Background())
		seen := make(chan string, 1)
		go func() {
			deadline := time.Now().Add(2 * time.Minute)
			for time.Now().Before(deadline) && ctx.Err() == nil {
				var db string
				err := watch.QueryRow(context.Background(), `SELECT datname FROM pg_stat_activity
					WHERE query LIKE '%pg_sleep%' AND query LIKE '%' || $1 || '%' AND pid <> pg_backend_pid() LIMIT 1`, marker).Scan(&db)
				if err == nil {
					seen <- db
					cancel()
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			close(seen)
		}()
		_, err = rehearse.Run(ctx, exitOptions(t, a, id, "SELECT pg_sleep(60) /* "+marker+" */;"))
		db, ok := <-seen
		if !ok {
			t.Fatalf("the migration was never seen running (Run: %v)", err)
		}
		if !strings.HasPrefix(db, clonePrefix(id)) {
			t.Fatalf("migration ran on %q, not a clone of %s", db, id)
		}
		if err == nil {
			t.Fatal("Run succeeded after its context was cancelled")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run: err = %v, want context.Canceled", err)
		}
		assertNoClones(t, a, id)
	})
}
