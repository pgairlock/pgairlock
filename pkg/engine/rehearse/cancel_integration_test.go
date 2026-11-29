//go:build integration

package rehearse

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// lockedTable creates a scratch table unique to this test in the admin
// database and holds ACCESS SHARE on it from another session, so an
// ALTER TABLE on it waits for the lock. release ends the blocker.
func lockedTable(t *testing.T, a *pgx.Conn) (table string, release func()) {
	t.Helper()
	ctx := context.Background()
	table = fmt.Sprintf("pgairlock_cancel_%d", time.Now().UnixNano())
	if _, err := a.Exec(ctx, "CREATE TABLE "+table+" (id int)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = a.Exec(context.Background(), "DROP TABLE IF EXISTS "+table) })
	b, err := pgx.ConnectConfig(ctx, a.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(context.Background()) })
	if _, err := b.Exec(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Exec(ctx, "SELECT * FROM "+table); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	return table, func() { once.Do(func() { _, _ = b.Exec(context.Background(), "COMMIT") }) }
}

// cancelWhenWaiting cancels when pid is seen waiting for a lock.
func cancelWhenWaiting(t *testing.T, a *pgx.Conn, pid func() uint32, cancel context.CancelFunc) {
	go func() {
		defer cancel()
		obs, err := pgx.ConnectConfig(context.Background(), a.Config().Copy())
		if err != nil {
			return
		}
		defer obs.Close(context.Background())
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			var waiting bool
			if p := pid(); p != 0 {
				_ = obs.QueryRow(context.Background(), `SELECT coalesce(bool_or(wait_event_type = 'Lock'), false) FROM pg_stat_activity WHERE pid = $1`, p).Scan(&waiting)
			}
			if waiting {
				return
			}
		}
	}()
}

// assertStopped releases the lock at once (a statement still queued for it
// then takes it and commits), then fails if the cancelled ALTER TABLE applied
// its column or pid still runs a statement.
func assertStopped(t *testing.T, a *pgx.Conn, pid uint32, table string, release func()) {
	t.Helper()
	ctx := context.Background()
	release()
	time.Sleep(300 * time.Millisecond)
	var added bool
	if err := a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'added' AND NOT attisdropped)`, table).Scan(&added); err != nil {
		t.Fatal(err)
	}
	if added {
		t.Errorf("the cancelled ALTER TABLE on %s was applied after the call returned", table)
	}
	var active bool
	if err := a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1 AND state = 'active')`, pid).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active {
		_, _ = a.Exec(ctx, "SELECT pg_terminate_backend($1, 2000)", pid)
		t.Errorf("backend %d still runs a statement after the cancelled call returned", pid)
	}
}

func testAdmin(t *testing.T) *pgx.Conn {
	t.Helper()
	a, err := pgx.Connect(context.Background(), labtest.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close(context.Background()) })
	return a
}

// A migration session on a clone (the config newClone hands to trials and
// attacks) whose context is cancelled while its statement waits for a lock
// must stop that statement on the server before migrate returns.
func TestCancelledMigrationStopsOnServer(t *testing.T) {
	a := testAdmin(t)
	table, release := lockedTable(t, a)
	ac := a.Config()
	r := &run{o: Options{Admin: a, Roles: &Roles{Rehearse: Credential{User: ac.User, Password: ac.Password}}}}
	c, err := pgx.ConnectConfig(context.Background(), r.sessionConfig(ac.Database))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	p := plan.Build(parse.ParseFile("cancel.sql", parse.NoTransactionHeader+"\nALTER TABLE "+table+" ADD COLUMN added int;\n"))

	ctx, cancel := context.WithCancel(context.Background())
	pid := c.PgConn().PID()
	cancelWhenWaiting(t, a, func() uint32 { return pid }, cancel)
	m := migrate(ctx, c, p)
	if m.Completed {
		t.Fatalf("migration completed while its table was locked: %+v", m)
	}
	assertStopped(t, a, pid, table, release)
	if m.SQLState != "57014" {
		t.Errorf("SQLSTATE %s (%s), want 57014: the server cancelled the statement", m.SQLState, m.Error)
	}
}

// A lease step whose context is cancelled (a lost heartbeat cancels it to
// "cancel our own lab statement"; SIGINT cancels it too) must stop the lab
// connection's statement on the server, and the lab connection stays usable.
func TestCancelledLeaseStepStopsLabStatement(t *testing.T) {
	a := testAdmin(t)
	table, release := lockedTable(t, a)
	cfg := labLease(a, fmt.Sprintf("cancel-test-%d", time.Now().UnixNano()))
	err := clone.WithLease(context.Background(), cfg, func(_ context.Context, l *clone.Lease) error {
		var pid uint32
		ready := make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		cancelWhenWaiting(t, a, func() uint32 {
			select {
			case <-ready:
				return pid
			default:
				return 0
			}
		}, cancel)
		serr := l.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
			pid = lab.PgConn().PID()
			close(ready)
			_, err := lab.Exec(ctx, "ALTER TABLE "+table+" ADD COLUMN added int")
			release() // at once: a statement still queued for the lock commits now
			return err
		})
		if serr == nil {
			t.Fatal("the lab statement completed while its table was locked")
		}
		assertStopped(t, a, pid, table, release)
		// The lab connection survived the cancel: the next step still works.
		return l.Step(context.Background(), func(ctx context.Context, lab *pgx.Conn) error {
			_, err := lab.Exec(ctx, "SELECT 1")
			if err != nil {
				return errors.Join(errors.New("lab connection unusable after a cancelled step"), err)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}
