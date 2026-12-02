package clone

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Prefix is the required name prefix of every clone database. Only databases
// with this prefix are ever created or dropped by this package.
const Prefix = "pgairlock_clone_"

// The lease is a session-level advisory lock (leaseKey) held by the admin
// session; it serializes cloning, cleanup and measurement (a FILE_COPY clone
// forces a checkpoint, which disturbs measurements). Ownership of the clone is
// the exact database name and OID, stored in session-local settings of the
// same admin session (ownerName, ownerOID), so only that session can drop that
// exact database and release the lease.
const (
	leaseKey  int64 = 0x7067_6169_726c_6f63 // "pgairloc"
	ownerName       = "pgairlock.lease_clone"
	ownerOID        = "pgairlock.lease_clone_oid"
)

// Error codes.
var (
	ErrNotLabTemplate = errors.New("source_not_lab_template")
	ErrLeaseBusy      = errors.New("clone_lease_busy")
	ErrBadName        = errors.New("clone_bad_name")
	ErrNotLeaseHolder = errors.New("clone_not_lease_holder")
)

// Clone is a created clone database.
type Clone struct {
	Name     string
	OID      uint32 // pg_database.oid of the created clone
	Template string
	Duration time.Duration // wall time of CREATE DATABASE
}

// CreateFromTemplate takes the clone lease on admin and creates database name
// from template with STRATEGY FILE_COPY (see CreateDatabaseSQL). admin must be connected to the
// maintenance database (postgres). The lease stays held by the admin session,
// bound to name, until Drop(name) on the same session. The template must be
// marked datistemplate and disallow connections. Connection registration must
// be validated by the caller against its application registry.
func CreateFromTemplate(ctx context.Context, admin *pgx.Conn, template, name string) (Clone, error) {
	if err := checkName(name); err != nil {
		return Clone{}, err
	}
	var isTemplate bool
	err := admin.QueryRow(ctx, `SELECT datistemplate AND NOT datallowconn FROM pg_database WHERE datname = $1`, template).Scan(&isTemplate)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isTemplate) {
		return Clone{}, fmt.Errorf("%w: %q", ErrNotLabTemplate, template)
	}
	if err != nil {
		return Clone{}, err
	}
	if err := acquireLease(ctx, admin); err != nil {
		return Clone{}, err
	}
	unlock, err := lockDatabaseName(ctx, admin, name)
	if err != nil {
		return Clone{}, errors.Join(err, releaseLease(ctx, admin))
	}
	defer unlock()
	start := time.Now()
	if _, err := admin.Exec(ctx, CreateDatabaseSQL(admin, name, template)); err != nil {
		return Clone{}, errors.Join(fmt.Errorf("clone: create %s: %w", name, err), releaseLease(ctx, admin))
	}
	d := time.Since(start)
	var oid uint32
	err = admin.QueryRow(ctx, `SELECT oid, set_config($2, datname, false), set_config($3, oid::text, false)
		FROM pg_database WHERE datname = $1`, name, ownerName, ownerOID).Scan(&oid, nil, nil)
	if err != nil {
		// The clone exists but ownership could not be recorded: keep the lease
		// (fail closed) so no other session clones until this one is closed.
		return Clone{}, fmt.Errorf("clone: record ownership of %s: %w", name, err)
	}
	return Clone{Name: name, OID: oid, Template: template, Duration: d}, nil
}

// lockDatabaseName serializes identity checks and DDL across both clone APIs.
// Other maintenance tools must use the same lock before reusing a clone name.
func lockDatabaseName(ctx context.Context, c *pgx.Conn, name string) (func(), error) {
	if _, err := c.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 102))", name); err != nil {
		return nil, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := c.Exec(ctx, "SELECT pg_advisory_unlock(hashtextextended($1, 102))", name); err != nil {
			_ = c.Close(context.Background())
		}
	}, nil
}

// owner returns the clone name and OID this session holds the lease for, or "" and 0.
func owner(ctx context.Context, admin *pgx.Conn) (string, uint32, error) {
	var name, oid string
	if err := admin.QueryRow(ctx, `SELECT coalesce(current_setting($1, true), ''), coalesce(current_setting($2, true), '')`,
		ownerName, ownerOID).Scan(&name, &oid); err != nil {
		return "", 0, err
	}
	var n uint32
	if _, err := fmt.Sscan(oid, &n); err != nil {
		return "", 0, nil
	}
	return name, n, nil
}

func clearOwner(ctx context.Context, admin *pgx.Conn) error {
	_, err := admin.Exec(ctx, `SELECT set_config($1, '', false), set_config($2, '', false)`, ownerName, ownerOID)
	return err
}

// Drop removes the clone and releases the lease. Only the session that created
// the clone may drop it, and only while a database with exactly that name and
// the recorded OID exists (ErrNotLeaseHolder otherwise; nothing is dropped or
// released). If the clone is already gone, the lease is released. The clone is
// ours, so sessions still connected to it (a probe, a scenario helper) are
// terminated by DROP DATABASE ... WITH (FORCE) (PostgreSQL 13+); sessions on
// any other database, including the template, are never touched.
func Drop(ctx context.Context, admin *pgx.Conn, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	held, err := holdsLease(ctx, admin)
	if err != nil {
		return err
	}
	ownName, ownOID, err := owner(ctx, admin)
	if err != nil {
		return err
	}
	if !held || ownName != name || ownOID == 0 {
		return fmt.Errorf("%w: this session did not create %q", ErrNotLeaseHolder, name)
	}
	unlock, err := lockDatabaseName(ctx, admin, name)
	if err != nil {
		return err
	}
	defer unlock()
	var cur uint32
	switch err := admin.QueryRow(ctx, `SELECT oid FROM pg_database WHERE datname = $1`, name).Scan(&cur); {
	case errors.Is(err, pgx.ErrNoRows):
		// Already gone: nothing to drop, the lease can be released.
		return errors.Join(clearOwner(ctx, admin), releaseLease(ctx, admin))
	case err != nil:
		return err
	case cur != ownOID:
		return fmt.Errorf("%w: %q now has OID %d, this session created OID %d", ErrNotLeaseHolder, name, cur, ownOID)
	}
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("clone: drop %s: %w", name, err)
	}
	return errors.Join(clearOwner(ctx, admin), releaseLease(ctx, admin))
}

// Leftovers takes the lease, lists the non-template databases whose name
// starts with prefix (which itself must start with Prefix), and releases the
// lease. It drops nothing and ends no session. While any session holds the
// lease (an active clone), it returns ErrLeaseBusy.
//
// A matching name does not establish ownership: nothing on this server records
// which databases this package created (ownership lives only in the creating
// session, which Drop checks by name and OID). A leftover may be an abandoned
// clone or an unrelated database that only shares the prefix, so callers report
// leftovers and a human removes them. Lease-recorded cleanup replaces this once
// clones are recorded in a lease table.
func Leftovers(ctx context.Context, admin *pgx.Conn, prefix string) (names []string, err error) {
	if !strings.HasPrefix(prefix, Prefix) {
		return nil, fmt.Errorf("%w: prefix %q must start with %q", ErrBadName, prefix, Prefix)
	}
	if err := acquireLease(ctx, admin); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, releaseLease(ctx, admin)) }()
	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database
		WHERE left(datname, length($1)) = $1 AND NOT datistemplate ORDER BY datname`, prefix)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func checkName(name string) error {
	if !strings.HasPrefix(name, Prefix) || len(name) > 63 {
		return fmt.Errorf("%w: %q must start with %q and be at most 63 bytes", ErrBadName, name, Prefix)
	}
	return nil
}

// holdsLease reports whether this session holds the lease advisory lock.
func holdsLease(ctx context.Context, admin *pgx.Conn) (bool, error) {
	var held bool
	err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory'
		AND pid = pg_backend_pid() AND granted AND objsubid = 1 AND ((classid::bigint << 32) | objid::bigint) = $1)`, leaseKey).Scan(&held)
	return held, err
}

func acquireLease(ctx context.Context, admin *pgx.Conn) error {
	// Advisory locks are re-entrant within a session, so check first whether
	// this session already holds the lease (one clone at a time, also per session).
	held, err := holdsLease(ctx, admin)
	if err != nil {
		return err
	}
	if held {
		return ErrLeaseBusy
	}
	var ok bool
	if err := admin.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, leaseKey).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrLeaseBusy
	}
	return nil
}

func releaseLease(ctx context.Context, admin *pgx.Conn) error {
	var ok bool
	if err := admin.QueryRow(ctx, `SELECT pg_advisory_unlock($1)`, leaseKey).Scan(&ok); err != nil {
		return fmt.Errorf("clone: release lease: %w", err)
	}
	if !ok {
		return errors.New("clone: release lease: lease was not held by this session")
	}
	return nil
}

// CreateDatabaseSQL returns the statement that creates database name as a
// file-level copy of template on the server c is connected to. PostgreSQL 15
// added STRATEGY with WAL_LOG as the default; clones ask for FILE_COPY. On
// PostgreSQL 14 the option does not exist (42601) and the copy is always a
// file copy, so the clause is left out there. The major version comes from
// the server_version the server reported at connection start.
func CreateDatabaseSQL(c *pgx.Conn, name, template string) string {
	return createDatabaseSQL(c.PgConn().ParameterStatus("server_version"), name, template)
}

func createDatabaseSQL(serverVersion, name, template string) string {
	sql := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize() + " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	major, digits := 0, 0
	for _, r := range serverVersion {
		if r < '0' || r > '9' {
			break
		}
		major, digits = major*10+int(r-'0'), digits+1
	}
	if digits > 0 && major < 15 {
		return sql // no STRATEGY before 15; the copy is a file copy
	}
	return sql + " STRATEGY FILE_COPY"
}
