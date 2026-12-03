//go:build integration

package clone

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func recordedClone(t *testing.T, a *pgx.Conn, server string) *string {
	t.Helper()
	var name *string
	if err := a.QueryRow(context.Background(), `SELECT clone_name FROM pgairlock_clone_leases WHERE server = $1`, server).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func createDB(t *testing.T, a *pgx.Conn, name string) {
	t.Helper()
	if _, err := a.Exec(context.Background(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})
}

// Triage #82: CreateClone never records a name it did not create. A database
// that already has the name makes CREATE DATABASE fail with duplicate_database;
// nothing is recorded, so neither DropClone nor a later takeover drops it.
func TestCreateClone_ExistingNameIsNeverRecorded(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	foreign := cloneName(t, "foreign")
	createDB(t, a, foreign)
	cfg := testConfig(t, "own1")
	err := WithLease(ctx, cfg, func(ctx context.Context, l *Lease) error {
		if _, err := l.CreateClone(ctx, tinyTemplate, foreign); !errors.Is(err, ErrCloneExists) {
			t.Errorf("CreateClone over an existing database: %v, want ErrCloneExists", err)
		}
		if n := recordedClone(t, a, cfg.Server); n != nil {
			t.Errorf("lease recorded %q after a failed create", *n)
		}
		if err := l.DropClone(ctx, foreign); !errors.Is(err, ErrNotLeaseHolder) {
			t.Errorf("DropClone of an unrecorded name: %v, want ErrNotLeaseHolder", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := cfg
	cfg2.Holder = "own2"
	if err := Sweep(ctx, cfg2); err != nil { // a takeover finds nothing to drop
		t.Fatal(err)
	}
	if !dbExists(t, a, foreign) {
		t.Fatal("a database the lease did not create was dropped")
	}
}

// Round-4 #82: a recorded clone that no longer exists is never dropped by
// name (someone could create that name in between): DropClone clears the
// record and sends no DROP DATABASE.
func TestDropClone_GoneCloneIsNotDroppedByName(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	log := &statementLog{}
	cfg := testConfig(t, "gone")
	dsn := testDSN(t)
	cfg.Connect = func(ctx context.Context) (*pgx.Conn, error) {
		c, err := pgx.ParseConfig(dsn)
		if err != nil {
			return nil, err
		}
		c.Tracer = log
		return pgx.ConnectConfig(ctx, c)
	}
	name := cloneName(t, "gone")
	err := WithLease(ctx, cfg, func(ctx context.Context, l *Lease) error {
		if _, err := l.CreateClone(ctx, tinyTemplate, name); err != nil {
			return err
		}
		if _, err := a.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			return err
		}
		before := len(log.all())
		if err := l.DropClone(ctx, name); err != nil {
			return err
		}
		for _, s := range log.all()[before:] {
			if strings.HasPrefix(s, "DROP DATABASE") {
				t.Errorf("DropClone dropped a missing clone by name: %q", s)
			}
		}
		if n := recordedClone(t, a, cfg.Server); n != nil {
			t.Errorf("record not cleared: %q", *n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Triage #82: cleanup drops a recorded name only while it still has the OID the
// lease created; a database recreated under that name by someone else survives
// DropClone and the takeover's pending_drop.
func TestCleanup_RecordedNameWithAnotherOIDIsKept(t *testing.T) {
	a := adminConn(t)
	tinyTemplate := ensureTinyTemplate(t, a)
	ctx := context.Background()
	replace := func(name string) {
		if _, err := a.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Fatal(err)
		}
		createDB(t, a, name)
	}

	cfg := testConfig(t, "oid1")
	cfg.TTL = DefaultLeaseTTL // replace runs without a heartbeat, and a busy server needs longer than testTTL
	name := cloneName(t, "oid")
	err := WithLease(ctx, cfg, func(ctx context.Context, l *Lease) error {
		if _, err := l.CreateClone(ctx, tinyTemplate, name); err != nil {
			return err
		}
		replace(name)
		if err := l.DropClone(ctx, name); !errors.Is(err, ErrNotLeaseHolder) {
			t.Errorf("DropClone of a replaced database: %v, want ErrNotLeaseHolder", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !dbExists(t, a, name) {
		t.Fatal("DropClone dropped a database with another OID")
	}

	cfgP := testConfig(t, "oidp")
	pend := cloneName(t, "oidp")
	if err := WithLease(ctx, cfgP, func(ctx context.Context, l *Lease) error {
		_, err := l.CreateClone(ctx, tinyTemplate, pend)
		return err // released with the clone still recorded: the next holder gets it as pending_drop
	}); err != nil {
		t.Fatal(err)
	}
	replace(pend)
	cfgP2 := cfgP
	cfgP2.Holder = "oidp2"
	if err := Sweep(ctx, cfgP2); err != nil {
		t.Fatal(err)
	}
	if !dbExists(t, a, pend) {
		t.Fatal("pending_drop dropped a database with another OID")
	}
}
