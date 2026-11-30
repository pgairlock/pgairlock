// Package store persists console state in Postgres (pgx/v5) and enforces the
// approval policy transactionally. Migrations are embedded and applied with goose.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx" for goose
	"github.com/pressly/goose/v3"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrate applies all pending embedded migrations.
func Migrate(ctx context.Context, dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, sub)
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// Querier is satisfied by *pgxpool.Pool and pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Options configure a Store.
type Options struct {
	// Sealer encrypts connection DSNs at rest. Required for connections.
	Sealer Sealer
	// EngineOverlay applies the engine's and registries' current inputs (engine
	// version, rule/attack versions, workload) to a manifest. It stands for
	// inputs that change without a store mutation path (R04); nil keeps the
	// recorded values.
	EngineOverlay func(m *proof.Manifest)
}

// Store is the console state database.
type Store struct {
	pool          *pgxpool.Pool
	dsn           string
	engineVersion string
	opts          Options

	hookAfterRead func() // tests only: runs in Decide after the change request is read
}

// Open connects to dsn. It does not migrate.
func Open(ctx context.Context, dsn string, opts Options) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool, dsn: dsn, opts: opts}, nil
}

func (s *Store) Close() { s.pool.Close() }

// ErrNotFound is returned by plain lookups (not by policy-checked actions,
// which return a policy not_found).
var ErrNotFound = errors.New("store: not found")

// inTx runs fn in a transaction, committing on success.
func (s *Store) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ActorKind is who performs an action.
type ActorKind string

const (
	ActorUser     ActorKind = "user"
	ActorToken    ActorKind = "token"
	ActorAdminCLI ActorKind = "admin_cli"
	ActorSystem   ActorKind = "system"
)

// Actor is an authenticated principal as the store sees it.
type Actor struct {
	Kind         ActorKind
	UserID       int64 // the user, or the token's owner
	TokenID      int64
	TokenProject int64 // token principals are limited to one project
	Agent        bool  // token scope agent:propose
	Name         string
	RequestID    string
}

// principal is the idempotency-key namespace of the actor.
func (a Actor) principal() string {
	if a.Kind == ActorToken {
		return fmt.Sprintf("token:%d", a.TokenID)
	}
	return fmt.Sprintf("%s:%d", a.Kind, a.UserID)
}

func nullable(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

// SetEngineOverlay configures binary-owned manifest inputs before serving requests.
func (s *Store) SetEngineOverlay(overlay func(*proof.Manifest)) { s.opts.EngineOverlay = overlay }
