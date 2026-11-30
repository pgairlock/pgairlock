package clone

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Lease protocol (.ai/specs/2026-11-28-rehearsal.md, "Lease"):
//
//   - State: one row per lab server in clone_leases (lab maintenance database),
//     with a fencing token from a sequence that is never reused.
//   - A holder keeps a session-level advisory lock on its lock connection for the
//     whole lab operation (Acquire → Release).
//   - Every lab step validates the token in a short committed transaction, runs on a
//     separate autocommit lab connection while a heartbeat on the lock connection
//     extends expires_at every TTL/3, and ends with a final heartbeat. A heartbeat
//     that matches no row, or a failed lock connection, means the lease is lost: the
//     step is cancelled and its result discarded.
//   - A waiter blocks on the advisory lock; after TakeoverWait it reads the row from a
//     second (admin) connection and acts only if expires_at <= now(): it cancels and
//     terminates the stale holder's lab backends and its lock backend, waits until
//     they are gone, then takes the lock. A live, heartbeating holder is never fenced out.
//   - With the lock held, the taker wins the row in one conditional update naming the
//     token it observed; the previous clone becomes pending_drop and only the winner
//     drops it. Lock order is always advisory lock first, then the row.

// Lease errors.
var (
	ErrLeaseLost    = errors.New("lease_lost")
	ErrLeaseTimeout = errors.New("lease_timeout")
	// ErrCloneExists: CreateClone found a database with that name already
	// (duplicate_database). It is not ours, so nothing is recorded.
	ErrCloneExists = errors.New("clone_exists")
	// ErrCloneRecorded: this lease already records a clone; drop it first.
	ErrCloneRecorded = errors.New("clone_already_recorded")
)

// Defaults (placeholders until calibrated).
const (
	DefaultLeaseTTL     = 30 * time.Second
	DefaultTakeoverWait = 60 * time.Second
	DefaultLeaseWait    = 10 * time.Minute
	DefaultCancelGrace  = 5 * time.Second
	appNamePrefix       = "pgairlock_lease_"
)

// Config configures a lease.
type Config struct {
	// Server identifies the lab server (one row in clone_leases).
	Server string
	// Holder identifies this run (recorded as holder_run and used as application_name).
	Holder string
	// Connect opens a new connection to the lab maintenance database (postgres).
	Connect func(ctx context.Context) (*pgx.Conn, error)
	// Key is the advisory lock key; 0 uses the package lease key (shared with CreateFromTemplate).
	Key          int64
	TTL          time.Duration
	TakeoverWait time.Duration
	WaitTimeout  time.Duration
	CancelGrace  time.Duration
	// Hooks are test seams; nil in production.
	Hooks Hooks
}

// Hooks let tests pause the protocol at the points the spec names.
type Hooks struct {
	AfterCreate          func() error                   // after CREATE commits, before recording its OID
	AfterStaleRead       func()                         // after observing an expired holder, before cancellation
	AfterValidate        func()                         // inside Step, after validation, before the first heartbeat
	BeforeHeartbeat      func()                         // before every periodic heartbeat (may block)
	BeforeTakeoverUpdate func() error                   // after the advisory lock, before the conditional update; an error aborts the takeover
	AfterTakeoverUpdate  func(pendingDrop string) error // after the update, before dropping pending_drop
}

func (c *Config) defaults() {
	if c.Key == 0 {
		c.Key = leaseKey
	}
	if c.TTL <= 0 {
		c.TTL = DefaultLeaseTTL
	}
	if c.TakeoverWait <= 0 {
		c.TakeoverWait = DefaultTakeoverWait
	}
	if c.WaitTimeout <= 0 {
		c.WaitTimeout = DefaultLeaseWait
	}
	if c.CancelGrace <= 0 {
		c.CancelGrace = DefaultCancelGrace
	}
}

func (c *Config) appName() string {
	// Scope backend identity to the server as well as the run.
	return fmt.Sprintf("%s%x", appNamePrefix, sha256.Sum256([]byte(c.Server+"\x00"+c.Holder)))[:63]
}

// Lease is a held clone lease. Its connections belong to it alone.
type Lease struct {
	cfg   Config
	lock  *pgx.Conn // advisory lock, validation and heartbeats
	lab   *pgx.Conn // autocommit lab DDL (CREATE/DROP DATABASE)
	token int64
	mu    sync.Mutex // one Step at a time
	conn  sync.Mutex // guards every use of the lock connection (heartbeat goroutine vs. step)
	lost  bool
}

// Token is the fencing token this lease holds.
func (l *Lease) Token() int64 { return l.token }

// LockPID is the backend pid of the lock connection (tests).
func (l *Lease) LockPID() uint32 { return l.lock.PgConn().PID() }

// LabPID is the backend pid of the lab connection (tests).
func (l *Lease) LabPID() uint32 { return l.lab.PgConn().PID() }

const schemaSQL = `
CREATE SEQUENCE IF NOT EXISTS pgairlock_lease_fence;
CREATE TABLE IF NOT EXISTS pgairlock_clone_leases (
  server        text PRIMARY KEY,
  fencing_token bigint NOT NULL,
  holder_run    text,
  clone_name    text,
  pending_drop  text,
  acquired_at   timestamptz,
  heartbeat_at  timestamptz,
  expires_at    timestamptz NOT NULL DEFAULT '-infinity'
);
ALTER TABLE pgairlock_clone_leases ADD COLUMN IF NOT EXISTS clone_oid bigint, ADD COLUMN IF NOT EXISTS pending_oid bigint`

func (c *Config) open(ctx context.Context) (*pgx.Conn, error) {
	conn, err := c.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "SELECT set_config('application_name', $1, false)", c.appName()); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return conn, nil
}

// Acquire waits for the lease (protocol "Acquire / takeover") and returns it
// held. The caller must call Release on every exit path (see WithLease).
func Acquire(ctx context.Context, cfg Config) (lease *Lease, err error) {
	cfg.defaults()
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, cfg.WaitTimeout)
	defer cancel()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && parent.Err() == nil {
			err = ErrLeaseTimeout
		}
	}()
	if cfg.Server == "" || cfg.Holder == "" || cfg.Connect == nil {
		return nil, errors.New("clone: lease config needs Server, Holder and Connect")
	}
	l := &Lease{cfg: cfg}
	if l.lock, err = cfg.open(ctx); err != nil {
		return nil, err
	}
	if l.lab, err = cfg.open(ctx); err != nil {
		_ = l.lock.Close(context.Background())
		return nil, err
	}
	admin, err := cfg.Connect(ctx) // second state connection for takeover reads; not part of the holder's identity
	if err != nil {
		l.closeConns()
		return nil, err
	}
	defer admin.Close(context.Background())

	deadline := time.Now().Add(cfg.WaitTimeout)
	for {
		if err := l.lockAdvisory(ctx, admin, deadline); err != nil {
			l.closeConns()
			return nil, err
		}
		retry, err := l.claim(ctx)
		if err == nil {
			return l, nil
		}
		// A failed pending-cleanup Step may have a heartbeat finishing.
		// Serialize teardown with it just as Release does.
		l.conn.Lock()
		l.unlockAdvisory()
		if !retry {
			l.closeConns()
		}
		l.conn.Unlock()
		if !retry {
			return nil, err
		}
		if time.Now().After(deadline) {
			l.closeConns()
			return nil, ErrLeaseTimeout
		}
		select {
		case <-ctx.Done():
			l.closeConns()
			return nil, ctx.Err()
		case <-time.After(cfg.TTL / 10):
		}
	}
}

// lockAdvisory takes the advisory lock, checking for a stale holder every TakeoverWait.
func (l *Lease) lockAdvisory(ctx context.Context, admin *pgx.Conn, deadline time.Time) error {
	for {
		if _, err := l.lock.Exec(ctx, fmt.Sprintf("SET lock_timeout = %d", l.cfg.TakeoverWait.Milliseconds())); err != nil {
			return err
		}
		_, err := l.lock.Exec(ctx, "SELECT pg_advisory_lock($1)", l.cfg.Key)
		if err == nil {
			_, err = l.lock.Exec(ctx, "SET lock_timeout = 0")
			return err
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			return err
		}
		if time.Now().After(deadline) {
			return ErrLeaseTimeout
		}
		if err := l.fenceStaleHolder(ctx, admin); err != nil {
			return err
		}
	}
}

// fenceStaleHolder acts only when the recorded lease has expired (the holder
// stopped heartbeating): it cancels, then terminates, the stale holder's lab
// backends and its lock backend, and waits until they are gone.
func (l *Lease) fenceStaleHolder(ctx context.Context, admin *pgx.Conn) error {
	// Freeze backend identities in the same snapshot that observes expiry.
	// Never re-query the advisory key after waiting: it may belong to a winner.
	var holder *string
	var expired bool
	var identities []string
	err := admin.QueryRow(ctx, `SELECT holder_run, expires_at <= now()
  FROM pgairlock_clone_leases WHERE server = $1`, l.cfg.Server).Scan(&holder, &expired)
	// The holder name is needed to derive its application identity. Take a new
	// snapshot guarded by that holder and the expiry predicate.
	if err == nil && expired && holder != nil {
		stale := Config{Server: l.cfg.Server, Holder: *holder}
		err = admin.QueryRow(ctx, `SELECT ARRAY(SELECT a.pid::text || '/' || a.backend_start::text
   FROM pg_stat_activity a WHERE a.pid <> pg_backend_pid() AND (a.application_name = $3
    OR (left(clone_name, length($4)) = $4 AND a.datid::bigint = clone_oid)
    OR (left(pending_drop, length($4)) = $4 AND a.datid::bigint = pending_oid)))
   FROM pgairlock_clone_leases WHERE server=$1 AND holder_run=$2 AND expires_at <= now()`,
			l.cfg.Server, *holder, stale.appName(), Prefix).Scan(&identities)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
		return nil
	}
	if err != nil {
		return err
	}
	if !expired || holder == nil {
		return nil
	}
	if l.cfg.Hooks.AfterStaleRead != nil {
		l.cfg.Hooks.AfterStaleRead()
	}
	victims := `SELECT pid FROM pg_stat_activity WHERE pid::text || '/' || backend_start::text = ANY($1::text[])`
	args := []any{identities}
	// Cancel running statements first; after the grace period terminate whatever
	// remains (an idle lock connection does not end on cancel).
	if _, err := admin.Exec(ctx, "SELECT pg_cancel_backend(pid) FROM ("+victims+") v", args...); err != nil {
		return err
	}
	graceEnd := time.Now().Add(l.cfg.CancelGrace)
	terminated := false
	for {
		var left int
		if err := admin.QueryRow(ctx, "SELECT count(*) FROM ("+victims+") v", args...).Scan(&left); err != nil {
			return err
		}
		if left == 0 {
			return nil // none of the stale holder's backends remains
		}
		if !terminated && time.Now().After(graceEnd) {
			if _, err := admin.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM ("+victims+") v", args...); err != nil {
				return err
			}
			terminated = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// claim runs, with the advisory lock held, the conditional takeover update and
// drops the previous holder's clone. retry is true when the row is held by a
// live holder that is between steps (wait and try again).
func (l *Lease) claim(ctx context.Context) (retry bool, err error) {
	if _, err := l.lock.Exec(ctx, schemaSQL); err != nil {
		return false, err
	}
	if _, err := l.lock.Exec(ctx, `INSERT INTO pgairlock_clone_leases (server, fencing_token)
		VALUES ($1, nextval('pgairlock_lease_fence')) ON CONFLICT (server) DO NOTHING`, l.cfg.Server); err != nil {
		return false, err
	}
	var observed int64
	var holder *string
	var expired bool
	if err := l.lock.QueryRow(ctx, `SELECT fencing_token, holder_run, expires_at <= now() FROM pgairlock_clone_leases WHERE server = $1`,
		l.cfg.Server).Scan(&observed, &holder, &expired); err != nil {
		return false, err
	}
	if holder != nil && !expired {
		return true, ErrLeaseTimeout // live holder between steps: wait
	}
	if l.cfg.Hooks.BeforeTakeoverUpdate != nil {
		if err := l.cfg.Hooks.BeforeTakeoverUpdate(); err != nil {
			return false, err
		}
	}
	token, pending, err := takeoverUpdate(ctx, l.lock, l.cfg.Server, l.cfg.Holder, observed, l.cfg.TTL)
	if err != nil {
		return false, err
	}
	l.token = token
	cleanup := func(ctx context.Context, _ *pgx.Conn) error {
		if l.cfg.Hooks.AfterTakeoverUpdate != nil {
			if err := l.cfg.Hooks.AfterTakeoverUpdate(pending.name); err != nil {
				return err
			}
		}
		if pending.name != "" {
			return l.dropPending(ctx, pending)
		}
		return nil
	}
	if pending.name != "" {
		// Pending cleanup is a lab operation, with the same heartbeat and final
		// fencing check as CREATE, migration work and ordinary cleanup.
		if err := l.Step(ctx, cleanup); err != nil {
			return false, err
		}
	} else if err := cleanup(ctx, l.lab); err != nil {
		return false, err
	}
	return false, nil
}

// takeoverUpdate is the single conditional update of the protocol: exactly one
// racer that observed token `observed` wins.
func takeoverUpdate(ctx context.Context, conn *pgx.Conn, server, holder string, observed int64, ttl time.Duration) (int64, pendingClone, error) {
	var token int64
	var pending *string
	var oid *int64
	err := conn.QueryRow(ctx, `UPDATE pgairlock_clone_leases SET fencing_token = nextval('pgairlock_lease_fence'),
		holder_run = $2,
		pending_drop = CASE WHEN clone_name IS NOT NULL THEN clone_name ELSE pending_drop END,
		pending_oid = CASE WHEN clone_name IS NOT NULL THEN clone_oid ELSE pending_oid END,
		clone_name = NULL, clone_oid = NULL,
		acquired_at = now(), heartbeat_at = now(), expires_at = now() + make_interval(secs => $4)
		WHERE server = $1 AND fencing_token = $3 AND (holder_run IS NULL OR expires_at <= now())
		RETURNING fencing_token, pending_drop, pending_oid`, server, holder, observed, ttl.Seconds()).Scan(&token, &pending, &oid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, pendingClone{}, ErrLeaseLost
	}
	if err != nil {
		return 0, pendingClone{}, err
	}
	if pending == nil {
		return token, pendingClone{}, nil
	}
	return token, pendingClone{name: *pending, oid: oid}, nil
}

// pendingClone is the previous holder's recorded clone: its name and the OID
// that holder created it with (nil for an unowned legacy row, zero for a
// reserved creation intent protected by the database-name advisory lock).
type pendingClone struct {
	name string
	oid  *int64
}

// currentOID returns the OID a database name has now (nil when it does not exist).
func currentOID(ctx context.Context, c *pgx.Conn, name string) (*int64, error) {
	var oid int64
	err := c.QueryRow(ctx, `SELECT oid::bigint FROM pg_database WHERE datname = $1`, name).Scan(&oid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &oid, nil
}

// dropPending drops the previous holder's recorded clone under our token and
// clears pending_drop. It drops only a name that still has the OID the previous
// holder created: a database recreated under that name by anyone else, or a
// legacy record without an OID, is left alone (reported by Leftovers) and the record
// is cleared.
func (l *Lease) dropPending(ctx context.Context, pc pendingClone) error {
	const clear = `UPDATE pgairlock_clone_leases SET pending_drop = NULL, pending_oid = NULL WHERE server = $1 AND fencing_token = $2`
	name := pc.name
	if !strings.HasPrefix(name, Prefix) || pc.oid == nil {
		return l.fenced(ctx, clear)
	}
	unlock, err := lockDatabaseName(ctx, l.lab, name)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := currentOID(ctx, l.lab, name)
	if err != nil {
		return err
	}
	if cur == nil || (*pc.oid != 0 && *cur != *pc.oid) {
		return l.fenced(ctx, clear) // gone, or not the database the lease created
	}
	if _, err := l.lab.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("clone: drop pending %s: %w", name, err)
	}
	var exists bool
	if err := l.lab.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("clone: pending clone %s still exists after drop", name)
	}
	return l.fenced(ctx, clear)
}

// fenced runs one committed statement on the lock connection that must match our token.
func (l *Lease) fenced(ctx context.Context, sql string, args ...any) error {
	l.conn.Lock()
	defer l.conn.Unlock()
	tag, err := l.lock.Exec(ctx, sql, append([]any{l.cfg.Server, l.token}, args...)...)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLeaseLost, err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

// heartbeat extends a live lease. An expired lease is never revived: once
// expires_at <= now() a waiter may already be fencing this holder, so the
// holder must treat the lease as lost.
func (l *Lease) heartbeat(ctx context.Context) error {
	return l.fenced(ctx, `UPDATE pgairlock_clone_leases SET heartbeat_at = now(),
		expires_at = now() + make_interval(secs => $3)
		WHERE server = $1 AND fencing_token = $2 AND expires_at > now()`, l.cfg.TTL.Seconds())
}

func (l *Lease) validate(ctx context.Context) error {
	l.conn.Lock()
	defer l.conn.Unlock()
	tx, err := l.lock.Begin(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLeaseLost, err)
	}
	defer tx.Rollback(context.Background())
	var ok bool
	err = tx.QueryRow(ctx, `SELECT fencing_token = $2 AND expires_at > now() FROM pgairlock_clone_leases
		WHERE server = $1 FOR SHARE`, l.cfg.Server, l.token).Scan(&ok)
	if err != nil || !ok {
		return ErrLeaseLost
	}
	return tx.Commit(ctx)
}

// Step runs one lab operation under the lease: validate, heartbeat every TTL/3
// while fn runs on the autocommit lab connection, final heartbeat. On a lost
// lease the step's context is cancelled and ErrLeaseLost is returned (the
// step's result must be discarded).
func (l *Lease) Step(ctx context.Context, fn func(ctx context.Context, lab *pgx.Conn) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer func() {
		if p := recover(); p != nil {
			l.lost = true
			l.conn.Lock()
			l.unlockAdvisory()
			l.closeConns()
			l.conn.Unlock()
			panic(p)
		}
	}()
	if l.lost {
		return ErrLeaseLost
	}
	// A cancelled caller (SIGINT) is not a lost lease: the lease stays usable
	// so the caller can still drop its clone with a fresh context.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := l.validate(ctx); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		l.lost = true
		return err
	}
	if l.cfg.Hooks.AfterValidate != nil {
		l.cfg.Hooks.AfterValidate()
	}
	if err := l.heartbeat(ctx); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		l.lost = true
		return err
	}
	// Heartbeats are lease bookkeeping, not the caller's work: they outlive a
	// cancelled caller, bounded by the TTL (after which the lease is gone anyway).
	beat := func() error {
		hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), l.cfg.TTL)
		defer cancel()
		return l.heartbeat(hctx)
	}
	stepCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	lostc := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	// The heartbeat goroutine is not waited for: it may be blocked (a stalled
	// heartbeat is exactly what lets a waiter take over). Every use of the lock
	// connection is serialized by l.conn, and it re-checks done before beating.
	go func() {
		t := time.NewTicker(l.cfg.TTL / 3)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if l.cfg.Hooks.BeforeHeartbeat != nil {
					l.cfg.Hooks.BeforeHeartbeat()
				}
				select {
				case <-done:
					return
				default:
				}
				if err := beat(); err != nil {
					close(lostc)
					cancel() // cancel our own lab statement
					return
				}
			}
		}
	}()
	err := fn(stepCtx, l.lab)
	select {
	case <-lostc:
		l.lost = true
		return ErrLeaseLost
	default:
	}
	if hbErr := beat(); hbErr != nil {
		l.lost = true
		return ErrLeaseLost
	}
	return err
}

// CreateClone records name under the token, then creates it from template on the lab connection.
func (l *Lease) CreateClone(ctx context.Context, template, name string) (Clone, error) {
	if err := checkName(name); err != nil {
		return Clone{}, err
	}
	var c Clone
	err := l.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		unlock, err := lockDatabaseName(ctx, lab, name)
		if err != nil {
			return err
		}
		defer unlock()
		var isTemplate bool
		err = lab.QueryRow(ctx, `SELECT datistemplate AND NOT datallowconn FROM pg_database WHERE datname = $1`, template).Scan(&isTemplate)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isTemplate) {
			return fmt.Errorf("%w: %q", ErrNotLabTemplate, template)
		}
		if err != nil {
			return err
		}
		if rec, _, err := l.recorded(ctx); err != nil {
			return err
		} else if rec != nil {
			return fmt.Errorf("%w: %q", ErrCloneRecorded, *rec)
		}
		// Reserve the absent name durably while holding its name lock. OID 0
		// is an explicit creation intent (NULL remains an unowned legacy row).
		// A sweeper taking this same lock can recover a committed CREATE even
		// if this worker never got to read its OID.
		if existing, err := currentOID(ctx, lab, name); err != nil {
			return err
		} else if existing != nil {
			return fmt.Errorf("%w: %q", ErrCloneExists, name)
		}
		if err := l.fenced(ctx, `UPDATE pgairlock_clone_leases SET clone_name=$3, clone_oid=0
            WHERE server=$1 AND fencing_token=$2 AND clone_name IS NULL`, name); err != nil {
			return err
		}
		start := time.Now()
		if _, err := lab.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE "+
			pgx.Identifier{template}.Sanitize()+" STRATEGY FILE_COPY"); err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "42P04" {
				// A non-cooperating creator won: relinquish the intent, never
				// treat its database as ours.
				clearErr := l.fenced(context.WithoutCancel(ctx), `UPDATE pgairlock_clone_leases
                    SET clone_name=NULL, clone_oid=NULL WHERE server=$1 AND fencing_token=$2`)
				return errors.Join(fmt.Errorf("%w: %q", ErrCloneExists, name), clearErr)
			}
			return fmt.Errorf("clone: create %s: %w", name, err)
		}
		if l.cfg.Hooks.AfterCreate != nil {
			if err := l.cfg.Hooks.AfterCreate(); err != nil {
				return err
			}
		}
		c = Clone{Name: name, Template: template, Duration: time.Since(start)}
		if err := lab.QueryRow(ctx, `SELECT oid FROM pg_database WHERE datname = $1`, name).Scan(&c.OID); err != nil {
			return err
		}
		if err := l.fenced(ctx, `UPDATE pgairlock_clone_leases SET clone_oid = $4
            WHERE server = $1 AND fencing_token = $2 AND clone_name = $3 AND clone_oid = 0`, name, int64(c.OID)); err != nil {
			// Keep durable intent for the sweeper; never perform unfenced DDL.
			return err
		}
		return nil
	})
	return c, err
}

// recorded returns the clone name and OID recorded under this lease's token.
func (l *Lease) recorded(ctx context.Context) (*string, *int64, error) {
	var name *string
	var oid *int64
	l.conn.Lock()
	err := l.lock.QueryRow(ctx, `SELECT clone_name, clone_oid FROM pgairlock_clone_leases WHERE server = $1 AND fencing_token = $2`,
		l.cfg.Server, l.token).Scan(&name, &oid)
	l.conn.Unlock()
	if err != nil {
		return nil, nil, ErrLeaseLost
	}
	return name, oid, nil
}

// DropClone drops the clone recorded under this lease and clears clone_name.
func (l *Lease) DropClone(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	return l.Step(ctx, func(ctx context.Context, lab *pgx.Conn) error {
		recorded, oid, err := l.recorded(ctx)
		if err != nil {
			return err
		}
		if recorded == nil || *recorded != name || oid == nil {
			return fmt.Errorf("%w: %q is not the clone recorded under this lease", ErrNotLeaseHolder, name)
		}
		unlock, err := lockDatabaseName(ctx, lab, name)
		if err != nil {
			return err
		}
		defer unlock()
		cur, err := currentOID(ctx, lab, name)
		if err != nil {
			return err
		}
		const clear = `UPDATE pgairlock_clone_leases SET clone_name = NULL, clone_oid = NULL WHERE server = $1 AND fencing_token = $2`
		if cur == nil {
			return l.fenced(ctx, clear) // already gone: never drop by name
		}
		if *cur != *oid {
			return fmt.Errorf("%w: %q now has OID %d, this lease created OID %d", ErrNotLeaseHolder, name, *cur, *oid)
		}
		if _, err := lab.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			return fmt.Errorf("clone: drop %s: %w", name, err)
		}
		return l.fenced(ctx, clear)
	})
}

func (l *Lease) unlockAdvisory() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var ok bool
	if err := l.lock.QueryRow(ctx, "SELECT pg_advisory_unlock($1)", l.cfg.Key).Scan(&ok); err != nil || !ok {
		// Unusable lock connection: closing it ends the session and frees the lock.
		_ = l.lock.Close(context.Background())
	}
}

func (l *Lease) closeConns() {
	for _, c := range []*pgx.Conn{l.lock, l.lab} {
		if c != nil {
			_ = c.Close(context.Background())
		}
	}
}

// Release gives the lease up: marks the row free (only under our token), releases
// the advisory lock and closes the connections. It is safe on every exit path.
func (l *Lease) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn.Lock()
	defer l.conn.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !l.lock.IsClosed() {
		_, _ = l.lock.Exec(ctx, `UPDATE pgairlock_clone_leases SET holder_run = NULL, expires_at = now()
			WHERE server = $1 AND fencing_token = $2`, l.cfg.Server, l.token)
		l.unlockAdvisory()
	}
	l.closeConns()
}

// WithLease acquires the lease, runs fn and releases the lease on every exit
// path: success, lease_lost, error, panic and context cancellation (SIGINT).
func WithLease(ctx context.Context, cfg Config, fn func(ctx context.Context, l *Lease) error) (err error) {
	l, err := Acquire(ctx, cfg)
	if err != nil {
		return err
	}
	defer l.Release() // runs during panics too; the panic continues afterwards
	return fn(ctx, l)
}

// Sweep is the startup sweep: it takes the lease (which drops any recorded
// pending_drop and the clone of an expired holder) and releases it.
func Sweep(ctx context.Context, cfg Config) error {
	return WithLease(ctx, cfg, func(context.Context, *Lease) error { return nil })
}
