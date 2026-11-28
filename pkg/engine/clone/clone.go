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

// leaseKey is the advisory lock key that serializes cloning and measurement
// (a FILE_COPY clone forces a checkpoint, which disturbs measurements).
const leaseKey int64 = 0x7067_6169_726c_6f63 // "pgairloc"

// Error codes.
var (
	ErrNotLabTemplate = errors.New("source_not_lab_template")
	ErrLeaseBusy      = errors.New("clone_lease_busy")
	ErrBadName        = errors.New("clone_bad_name")
)

// Clone is a created clone database.
type Clone struct {
	Name     string
	Template string
	Duration time.Duration // wall time of CREATE DATABASE
}

// CreateFromTemplate takes the clone lease on admin and creates database name
// from template with STRATEGY FILE_COPY. admin must be connected to the
// maintenance database (postgres). The lease stays held by the admin session
// until Drop. The template must be marked datistemplate.
func CreateFromTemplate(ctx context.Context, admin *pgx.Conn, template, name string) (Clone, error) {
	if err := checkName(name); err != nil {
		return Clone{}, err
	}
	var isTemplate bool
	err := admin.QueryRow(ctx, `SELECT datistemplate FROM pg_database WHERE datname = $1`, template).Scan(&isTemplate)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isTemplate) {
		return Clone{}, fmt.Errorf("%w: %q", ErrNotLabTemplate, template)
	}
	if err != nil {
		return Clone{}, err
	}
	if err := acquireLease(ctx, admin); err != nil {
		return Clone{}, err
	}
	start := time.Now()
	sql := fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s STRATEGY FILE_COPY",
		pgx.Identifier{name}.Sanitize(), pgx.Identifier{template}.Sanitize())
	if _, err := admin.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
		_ = releaseLease(ctx, admin)
		return Clone{}, fmt.Errorf("clone: create %s: %w", name, err)
	}
	return Clone{Name: name, Template: template, Duration: time.Since(start)}, nil
}

// Drop removes the clone and releases the lease. It never terminates other
// backends: if the clone is still in use, the DROP fails and the lease is kept.
func Drop(ctx context.Context, admin *pgx.Conn, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if _, err := admin.PgConn().Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()).ReadAll(); err != nil {
		return fmt.Errorf("clone: drop %s: %w", name, err)
	}
	return releaseLease(ctx, admin)
}

// CleanupStale drops all non-template databases whose name starts with prefix
// (which itself must start with Prefix). It returns the dropped names. A
// database that cannot be dropped (for example, still in use) is reported in
// the returned error and left in place.
func CleanupStale(ctx context.Context, admin *pgx.Conn, prefix string) ([]string, error) {
	if !strings.HasPrefix(prefix, Prefix) {
		return nil, fmt.Errorf("%w: prefix %q must start with %q", ErrBadName, prefix, Prefix)
	}
	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database
		WHERE left(datname, length($1)) = $1 AND NOT datistemplate ORDER BY datname`, prefix)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var dropped []string
	var errs []error
	for _, n := range names {
		if _, err := admin.PgConn().Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{n}.Sanitize()).ReadAll(); err != nil {
			errs = append(errs, fmt.Errorf("clone: drop stale %s: %w", n, err))
			continue
		}
		dropped = append(dropped, n)
	}
	return dropped, errors.Join(errs...)
}

func checkName(name string) error {
	if !strings.HasPrefix(name, Prefix) || len(name) > 63 {
		return fmt.Errorf("%w: %q must start with %q and be at most 63 bytes", ErrBadName, name, Prefix)
	}
	return nil
}

func acquireLease(ctx context.Context, admin *pgx.Conn) error {
	// Advisory locks are re-entrant within a session, so check first whether
	// this session already holds the lease (one clone at a time, also per session).
	var held bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory'
		AND pid = pg_backend_pid() AND granted AND ((classid::bigint << 32) | objid::bigint) = $1)`, leaseKey).Scan(&held); err != nil {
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
	return admin.QueryRow(ctx, `SELECT pg_advisory_unlock($1)`, leaseKey).Scan(&ok)
}
