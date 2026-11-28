//go:build integration

package clone_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/clone"
)

func admin(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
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
	name := clone.Prefix + "it_create"
	_, _ = clone.CleanupStale(ctx, a, name)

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

func TestRefusesNonTemplate(t *testing.T) {
	a := admin(t)
	_, err := clone.CreateFromTemplate(context.Background(), a, "postgres", clone.Prefix+"it_refuse")
	if !errors.Is(err, clone.ErrNotLabTemplate) {
		t.Fatalf("err = %v, want source_not_lab_template", err)
	}
	_, err = clone.CreateFromTemplate(context.Background(), a, "does_not_exist", clone.Prefix+"it_refuse")
	if !errors.Is(err, clone.ErrNotLabTemplate) {
		t.Fatalf("err = %v, want source_not_lab_template", err)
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
	n1, n2 := clone.Prefix+"it_lease1", clone.Prefix+"it_lease2"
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

// Finding 1: cleanup takes the same lease, so it can never drop the clone of an active rehearsal.
func TestCleanupStaleDoesNotDropActiveClone(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	active := clone.Prefix + "it_active_a"
	if _, err := clone.CreateFromTemplate(ctx, a, golden.TestTemplate, active); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clone.Drop(ctx, a, active) })

	b, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	dropped, err := clone.CleanupStale(ctx, b, clone.Prefix+"it_active_")
	if !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("cleanup from a second session while the lease is held: err = %v, want clone_lease_busy", err)
	}
	if len(dropped) != 0 || !exists(t, a, active) {
		t.Fatalf("cleanup dropped the active clone (dropped=%v)", dropped)
	}
	// The holder itself must not clean up its own active clone either.
	if _, err := clone.CleanupStale(ctx, a, clone.Prefix+"it_active_"); !errors.Is(err, clone.ErrLeaseBusy) {
		t.Fatalf("cleanup by the lease holder: err = %v, want clone_lease_busy", err)
	}
	if !exists(t, a, active) {
		t.Fatal("active clone dropped by its own session's cleanup")
	}
}

// Finding 2: the lease is bound to the clone and the session that created it.
func TestDropOfOtherNameCannotReleaseLease(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	nameA, nameB := clone.Prefix+"it_bound_a", clone.Prefix+"it_bound_b"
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
		SELECT 'pgairlock_clone_it_h' || i AS n, hashtext('pgairlock_clone_it_h' || i) AS h FROM generate_series(1, 400000) i)
		SELECT min(n), max(n) FROM c GROUP BY h HAVING count(*) > 1 LIMIT 1`).Scan(&n1, &n2)
	if err != nil {
		t.Fatalf("no hashtext collision found: %v", err)
	}
	var h1, h2 int32
	_ = a.QueryRow(ctx, `SELECT hashtext($1), hashtext($2)`, n1, n2).Scan(&h1, &h2)
	if n1 == n2 || h1 != h2 {
		t.Fatalf("not a collision: %s %s", n1, n2)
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
	name := clone.Prefix + "it_oid"
	_, _ = clone.CleanupStale(ctx, a, name)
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

func TestCleanupStale(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	prefix := clone.Prefix + "it_stale_"
	for _, n := range []string{prefix + "a", prefix + "b"} {
		if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{n}.Sanitize()+" TEMPLATE "+golden.TestTemplate); err != nil {
			t.Fatal(err)
		}
	}
	dropped, err := clone.CleanupStale(ctx, a, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if len(dropped) != 2 {
		t.Fatalf("dropped = %v", dropped)
	}
	if _, err := clone.CleanupStale(ctx, a, "pgairlock_golden"); !errors.Is(err, clone.ErrBadName) {
		t.Fatalf("prefix outside clone namespace must be refused: %v", err)
	}
}

// Review #96 blocker: a name prefix does not establish ownership. A database
// that matches the prefix but was not created through a lease, with a session
// on it, survives cleanup with its session; an abandoned clone (its creating
// session closed, nobody connected) is still removed.
func TestCleanupStaleNeverForcesUnrecordedDatabase(t *testing.T) {
	a := admin(t)
	ctx := context.Background()
	prefix := clone.Prefix + "it_unrec_"
	unrelated, abandoned := prefix+"inuse", prefix+"abandoned"
	for _, n := range []string{unrelated, abandoned} {
		_, _ = a.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
	}
	t.Cleanup(func() {
		for _, n := range []string{unrelated, abandoned} {
			_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()+" WITH (FORCE)")
		}
	})

	// Abandoned clone: created through the lease by a session that then went away.
	creator, err := pgx.ConnectConfig(ctx, a.Config())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clone.CreateFromTemplate(ctx, creator, golden.TestTemplate, abandoned); err != nil {
		t.Fatal(err)
	}
	_ = creator.Close(ctx)

	// Unrelated database that only happens to match the prefix, with an open session.
	if _, err := a.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{unrelated}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	cfg := a.Config().Copy()
	cfg.Database = unrelated
	user, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = user.Close(context.Background()) })

	dropped, err := clone.CleanupStale(ctx, a, prefix)
	if err == nil {
		t.Fatal("cleanup must report the database it could not drop")
	}
	t.Logf("cleanup reported: %v", err)
	if len(dropped) != 1 || dropped[0] != abandoned {
		t.Fatalf("dropped = %v, want only the abandoned clone %s", dropped, abandoned)
	}
	var exists bool
	if err := a.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, unrelated).Scan(&exists); err != nil || !exists {
		t.Fatalf("unrecorded database %s was dropped (exists=%v, err=%v)", unrelated, exists, err)
	}
	if err := user.Ping(ctx); err != nil {
		t.Fatalf("the session on the unrecorded database was terminated: %v", err)
	}
}
