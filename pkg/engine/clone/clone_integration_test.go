//go:build integration

package clone_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

// runID makes every database name of this test run unique, so tests never
// touch a database another run (or anyone else) created.
var runID = func() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}()

// uniq returns a clone name unique to this run and fails if it already exists
// (a collision is never resolved by dropping someone else's database). Each test
// cleans up only the databases it created under these names.
func uniq(t *testing.T, a *pgx.Conn, base string) string {
	t.Helper()
	n := clone.Prefix + "it_" + runID + "_" + base
	if exists(t, a, n) {
		t.Fatalf("name collision: %s already exists", n)
	}
	return n
}

func admin(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := labtest.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	if err := golden.EnsureTestTemplate(ctx, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCreateFromTemplateAndDrop(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	name := uniq(t, a, "create")

	c, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, name)
	if err != nil {
		t.Fatal(err)
	}
	if c.Duration <= 0 {
		t.Fatalf("creation duration not recorded: %+v", c)
	}
	cfg := a.Config().Copy()
	cfg.Database = name
	cc, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := cc.QueryRow(ctx, `SELECT count(*) FROM customer_interactions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if want := int64(golden.TestOptions.Interactions + 1); n != want {
		t.Fatalf("rows = %d, want %d", n, want)
	}
	var sentinel string
	if err := cc.QueryRow(ctx, `SELECT kind FROM customer_interactions WHERE id = $1`, golden.SentinelID).Scan(&sentinel); err != nil || sentinel != "sentinel" {
		t.Fatalf("sentinel row missing: %q %v", sentinel, err)
	}

	// Regression (spike CI flake, SQLSTATE 55006): a session still connected to
	// the clone does not block the drop; WITH (FORCE) ends it.
	if err := clone.Drop(ctx, a, name); err != nil {
		t.Fatalf("drop of a clone with an open connection: %v", err)
	}
	if err := cc.Ping(ctx); err == nil {
		t.Fatal("the connection to the dropped clone must have been terminated")
	}
	_ = cc.Close(ctx)
	var exists bool
	_ = a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists)
	if exists {
		t.Fatal("clone still exists after drop")
	}
}

// A refused source is never touched: a session held open on it (on postgres,
// and on a non-template user database) keeps its backend (issue #17, T17.3).
func TestRefusesNonTemplate(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	_, err := clone.CreateFromTemplate(ctx, a, "does_not_exist", uniq(t, a, "refuse"))
	if !errors.Is(err, clone.ErrNotLabTemplate) {
		t.Fatalf("err = %v, want source_not_lab_template", err)
	}
	userDB := "pgairlock_it_" + runID + "_userdb"
	if exists(t, a, userDB) {
		t.Fatalf("name collision: %s already exists", userDB)
	}
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{userDB}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{userDB}.Sanitize()+" WITH (FORCE)")
	})
	lcfg := clone.Config{Server: "it-refuse-" + runID, Holder: "refuse", Key: 0x7265_6675_7365, // own key: never the lab lease
		Connect: func(ctx context.Context) (*pgx.Conn, error) { return pgx.ConnectConfig(ctx, a.Config().Copy()) }}
	for _, src := range []string{"postgres", userDB} {
		cfg := a.Config().Copy()
		cfg.Database = src
		held, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		pid := held.PgConn().PID()
		if _, err := clone.CreateFromTemplate(ctx, a, src, uniq(t, a, "refuse")); !errors.Is(err, clone.ErrNotLabTemplate) {
			t.Fatalf("%s: err = %v, want source_not_lab_template", src, err)
		}
		err = clone.WithLease(ctx, lcfg, func(ctx context.Context, l *clone.Lease) error {
			_, err := l.CreateClone(ctx, src, uniq(t, a, "refuse"))
			return err
		})
		if !errors.Is(err, clone.ErrNotLabTemplate) {
			t.Fatalf("%s (lease): err = %v, want source_not_lab_template", src, err)
		}
		var alive bool
		if err := a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1 AND datname = $2)`, pid, src).Scan(&alive); err != nil {
			t.Fatal(err)
		}
		if !alive {
			t.Errorf("%s: the session (pid %d) on the refused source was terminated", src, pid)
		}
		if err := held.Ping(ctx); err != nil {
			t.Errorf("%s: the session on the refused source no longer answers: %v", src, err)
		}
		_ = held.Close(ctx)
	}

	// Sessions on postgres and on a user database stay alive while a clone is
	// made from the lab template and dropped (directly and under a lease).
	type session struct {
		db  string
		pid uint32
		c   *pgx.Conn
	}
	var held []session
	for _, db := range []string{"postgres", userDB} {
		cfg := a.Config().Copy()
		cfg.Database = db
		c, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(ctx)
		held = append(held, session{db, c.PgConn().PID(), c})
	}
	name := uniq(t, a, "foreign")
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, name); err != nil {
		t.Fatal(err)
	}
	if err := clone.Drop(ctx, a, name); err != nil {
		t.Fatal(err)
	}
	leased := uniq(t, a, "foreign_l")
	if err := clone.WithLease(ctx, lcfg, func(ctx context.Context, l *clone.Lease) error {
		if _, err := l.CreateClone(ctx, golden.TestTemplate, leased); err != nil {
			return err
		}
		return l.DropClone(ctx, leased)
	}); err != nil {
		t.Fatal(err)
	}
	for _, s := range held {
		var alive bool
		if err := a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = $1 AND datname = $2)`, s.pid, s.db).Scan(&alive); err != nil {
			t.Fatal(err)
		}
		if !alive {
			t.Errorf("%s: the session (pid %d) was terminated by a clone of the lab template", s.db, s.pid)
		}
		if err := s.c.Ping(ctx); err != nil {
			t.Errorf("%s: the session no longer answers after a clone: %v", s.db, err)
		}
	}
}

func TestRefusesNameWithoutPrefix(t *testing.T) {
	a := admin(t)
	if _, err := clone.CreateFromTemplate(context.Background(), a, golden.TestTemplate, "postgres2"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("err = %v", err)
	}
	if err := clone.Drop(context.Background(), a, "postgres"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("err = %v", err)
	}
}

func TestOneCloneAtATime(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	n1, n2 := uniq(t, a, "lease1"), uniq(t, a, "lease2")
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, n1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Drop(ctx, a, n1) })

	// Same session: refused.
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, n2); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("same session: err = %v, want clone_lease_busy", err)
	}
	// Other session: refused.
	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, n2); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("other session: err = %v, want clone_lease_busy", err)
	}
	if err := clone.Drop(ctx, a, n1); err != nil {
		t.Fatal(err)
	}
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, n2); err != nil {
		t.Fatalf("after release: %v", err)
	}
	if err := clone.Drop(ctx, b, n2); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, a *pgx.Conn, name string) bool {
	t.Helper()
	var ok bool
	if err := a.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

// Finding 1: listing leftovers takes the same lease, so an active rehearsal's
// clone is never reported as a leftover.
func TestLeftoversBusyWhileCloneActive(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	activePrefix := uniq(t, a, "active_")
	active := activePrefix + "a"
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, active); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Drop(ctx, a, active) })

	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	left, err := clone.Leftovers(ctx, b, activePrefix)
	if !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("leftovers from a second session while the lease is held: err = %v, want clone_lease_busy", err)
	}
	if len(left) != 0 || !exists(t, a, active) {
		t.Fatalf("active clone reported or dropped (left=%v)", left)
	}
	// The holder itself does not see its own active clone as a leftover either.
	if _, err := clone.Leftovers(ctx, a, activePrefix); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("leftovers by the lease holder: err = %v, want clone_lease_busy", err)
	}
	if !exists(t, a, active) {
		t.Fatal("active clone dropped")
	}
}

// Finding 2: the lease is bound to the clone and the session that created it.
func TestDropOfOtherNameCannotReleaseLease(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	nameA, nameB := uniq(t, a, "bound_a"), uniq(t, a, "bound_b")
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, nameA); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Drop(ctx, a, nameA) })

	// Same session, different name: rejected, lease kept.
	if err := clone.Drop(ctx, a, nameB); !errors.Is(err, clone.ErrNotLeaseHolder) {
		t.Fatalf("drop of a name this session did not create: err = %v, want clone_not_lease_holder", err)
	}
	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	// Other session, same name as A: rejected, A stays, lease kept.
	if err := clone.Drop(ctx, b, nameA); !errors.Is(err, clone.ErrNotLeaseHolder) {
		t.Fatalf("drop of A from another session: err = %v, want clone_not_lease_holder", err)
	}
	if !exists(t, a, nameA) {
		t.Fatal("clone A dropped by a session that does not hold its lease")
	}
	// The lease is still held: a second session still cannot clone.
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, nameB); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("lease was released by a foreign drop: err = %v", err)
	}
	if err := clone.Drop(ctx, a, nameA); err != nil {
		t.Fatalf("owner drop: %v", err)
	}
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, nameB); err != nil {
		t.Fatalf("after owner drop: %v", err)
	}
	if err := clone.Drop(ctx, b, nameB); err != nil {
		t.Fatal(err)
	}
}

// Review round 3, finding 1: ownership is the exact name and OID, not a 32-bit
// hash of the name. Two different names with the same hashtext() must not be
// able to drop each other or release each other's lease.
func TestDropOfHashCollidingNameIsRejected(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	var n1, n2 string
	// Birthday search for a hashtext collision among valid clone names.
	err := a.QueryRow(ctx, `WITH c AS (
		SELECT $1 || i AS n, hashtext($1 || i) AS h FROM generate_series(1, 400000) i)
		SELECT min(n), max(n) FROM c GROUP BY h HAVING count(*) > 1 LIMIT 1`, uniq(t, a, "h")).Scan(&n1, &n2)
	if err != nil {
		t.Fatalf("no hashtext collision found: %v", err)
	}
	var h1, h2 int32
	_ = a.QueryRow(ctx, `SELECT hashtext($1), hashtext($2)`, n1, n2).Scan(&h1, &h2)
	if n1 == n2 || h1 != h2 {
		t.Fatalf("not a collision: %s %s", n1, n2)
	}
	if exists(t, a, n1) || exists(t, a, n2) {
		t.Fatalf("name collision: %s or %s already exists", n1, n2)
	}
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, n1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Drop(ctx, a, n1) })
	if err := clone.Drop(ctx, a, n2); !errors.Is(err, clone.ErrNotLeaseHolder) {
		t.Fatalf("drop of colliding name %s (clone is %s): err = %v, want clone_not_lease_holder", n2, n1, err)
	}
	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	if _, err := clone.CreateFromTemplate(ctx, b, golden.TestTemplate, n2); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("lease released by a colliding drop: err = %v", err)
	}
	if !exists(t, a, n1) {
		t.Fatal("clone dropped by a colliding name")
	}
}

// The same name recreated by someone else (new OID) is not the lease holder's clone.
func TestDropRejectsRecreatedDatabaseWithSameName(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	name := uniq(t, a, "oid")
	c, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, name)
	if err != nil {
		t.Fatal(err)
	}
	if c.OID == 0 {
		t.Fatal("clone OID not recorded")
	}
	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(ctx) })
	if _, err := b.Exec(ctx, "DROP DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+golden.TestTemplate); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = b.Exec(ctx, "DROP DATABASE IF EXISTS "+name) })
	if err := clone.Drop(ctx, a, name); !errors.Is(err, clone.ErrNotLeaseHolder) {
		t.Fatalf("drop of a same-name database with a different OID: err = %v, want clone_not_lease_holder", err)
	}
	if !exists(t, a, name) {
		t.Fatal("someone else's database was dropped")
	}
}

// Review #96 blocker (data loss): a name prefix does not establish ownership,
// and without a lease table nothing records a database as ours. Leftovers
// reports every prefix-matching database and drops none: an unrecorded,
// populated, unconnected one; one with an open session (which keeps it); and
// an abandoned clone whose creating session is gone.
func TestLeftoversReportsAndDropsNothing(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	prefix := uniq(t, a, "left_")
	populated, inuse, abandoned := prefix+"a_populated", prefix+"b_inuse", prefix+"c_abandoned"
	all := []string{populated, inuse, abandoned}
	for _, n := range all {
		if exists(t, a, n) {
			t.Fatalf("name collision: %s already exists", n)
		}
	}
	var created []string
	t.Cleanup(func() {
		for _, n := range created { // only what this run created
			_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
		}
	})

	// Unrecorded and populated (a copy of the test template's rows), nobody connected.
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{populated}.Sanitize()+" TEMPLATE "+golden.TestTemplate); err != nil {
		t.Fatal(err)
	}
	created = append(created, populated)
	// Unrecorded, with an open session.
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{inuse}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	created = append(created, inuse)
	cfg := a.Config().Copy()
	cfg.Database = inuse
	user, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = user.Close(context.Background()) })
	// Abandoned: created through the lease by a session that then went away.
	creator, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clone.CreateFromTemplate(ctx, creator, golden.TestTemplate, abandoned); err != nil {
		t.Fatal(err)
	}
	created = append(created, abandoned)
	_ = creator.Close(ctx)

	left, err := clone.Leftovers(ctx, a, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(left) != fmt.Sprint(all) {
		t.Fatalf("leftovers = %v, want %v", left, all)
	}
	for _, n := range all {
		if !exists(t, a, n) {
			t.Fatalf("%s was dropped", n)
		}
	}
	var rows int64
	pcfg := a.Config().Copy()
	pcfg.Database = populated
	pc, err := pgx.ConnectConfig(ctx, pcfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close(ctx)
	if err := pc.QueryRow(ctx, `SELECT count(*) FROM customer_interactions`).Scan(&rows); err != nil || rows == 0 {
		t.Fatalf("populated database lost its rows (rows=%d, err=%v)", rows, err)
	}
	if err := user.Ping(ctx); err != nil {
		t.Fatalf("the session on %s was terminated: %v", inuse, err)
	}
	if _, err := clone.Leftovers(ctx, a, "pgairlock_golden"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("prefix outside clone namespace must be refused: %v", err)
	}
}
