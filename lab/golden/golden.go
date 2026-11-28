// Package golden builds the deterministic lab template database used by rehearsals.
package golden

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// SentinelID is the primary key of the sentinel row in every lab table.
// Write probes update this row and roll back.
const SentinelID int64 = 0

// Options configures Generate.
type Options struct {
	Database     string // template database name, e.g. pgairlock_golden
	Customers    int    // number of customers (sentinel excluded)
	Interactions int    // number of customer_interactions rows (sentinel excluded)
	Seed         uint64
	Force        bool // drop and recreate an existing database
}

// ErrExists is returned when the database exists and Force is false.
var ErrExists = errors.New("golden: database already exists (use force to recreate)")

var kinds = []string{"call", "email", "chat", "visit", "refund", "complaint", "survey", "note"}
var words = strings.Fields("order invoice delivery late damaged thanks question account password upgrade cancel renew discount warranty support follow-up callback resolved escalated pending")

const schemaSQL = `
CREATE TABLE customers (
  id bigint PRIMARY KEY,
  name text,
  created_at timestamptz
);
CREATE TABLE customer_interactions (
  id bigserial PRIMARY KEY,
  customer_id bigint NOT NULL REFERENCES customers(id),
  kind text NOT NULL,
  body text,
  occurred_at timestamptz NOT NULL
);`

// Generate creates the template database from scratch and returns how long it took.
// admin must be connected to a maintenance database (postgres); its config is
// copied and pointed at the new database to load the data with COPY.
func Generate(ctx context.Context, admin *pgx.Conn, opts Options) (time.Duration, error) {
	start := time.Now()
	if opts.Database == "" || opts.Customers < 1 || opts.Interactions < 0 {
		return 0, fmt.Errorf("golden: invalid options %+v", opts)
	}
	ident := pgx.Identifier{opts.Database}.Sanitize()
	var exists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, opts.Database).Scan(&exists); err != nil {
		return 0, err
	}
	if exists {
		if !opts.Force {
			return 0, ErrExists
		}
		if err := simple(ctx, admin, "ALTER DATABASE "+ident+" IS_TEMPLATE false"); err != nil {
			return 0, err
		}
		if err := simple(ctx, admin, "DROP DATABASE "+ident); err != nil {
			return 0, err
		}
	}
	if err := simple(ctx, admin, "CREATE DATABASE "+ident+" TEMPLATE template0"); err != nil {
		return 0, err
	}

	cfg := admin.Config().Copy()
	cfg.Database = opts.Database
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return 0, err
	}
	if err := load(ctx, conn, opts); err != nil {
		_ = conn.Close(ctx)
		return 0, err
	}
	if err := conn.Close(ctx); err != nil {
		return 0, err
	}
	if err := simple(ctx, admin, "ALTER DATABASE "+ident+" IS_TEMPLATE true ALLOW_CONNECTIONS false"); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}

func load(ctx context.Context, conn *pgx.Conn, opts Options) error {
	if err := simple(ctx, conn, schemaSQL); err != nil {
		return err
	}
	rng := rand.New(rand.NewPCG(opts.Seed, opts.Seed^0x9e3779b97f4a7c15))
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	const span = int64(2 * 365 * 24 * time.Hour)

	i := -1
	_, err := conn.CopyFrom(ctx, pgx.Identifier{"customers"}, []string{"id", "name", "created_at"},
		pgx.CopyFromFunc(func() ([]any, error) {
			i++
			if i > opts.Customers {
				return nil, nil
			}
			if i == 0 {
				return []any{SentinelID, "sentinel", base}, nil
			}
			return []any{int64(i), fmt.Sprintf("customer-%06d", i), base.Add(time.Duration(rng.Int64N(span)))}, nil
		}))
	if err != nil {
		return fmt.Errorf("golden: copy customers: %w", err)
	}

	j := -1
	var sb strings.Builder
	_, err = conn.CopyFrom(ctx, pgx.Identifier{"customer_interactions"}, []string{"id", "customer_id", "kind", "body", "occurred_at"},
		pgx.CopyFromFunc(func() ([]any, error) {
			j++
			if j > opts.Interactions {
				return nil, nil
			}
			if j == 0 {
				return []any{SentinelID, SentinelID, "sentinel", "sentinel row for write probes", base}, nil
			}
			sb.Reset()
			n := 4 + rng.IntN(12)
			for w := 0; w < n; w++ {
				if w > 0 {
					sb.WriteByte(' ')
				}
				sb.WriteString(words[rng.IntN(len(words))])
			}
			return []any{int64(j), 1 + rng.Int64N(int64(opts.Customers)), kinds[rng.IntN(len(kinds))], sb.String(),
				base.Add(time.Duration(rng.Int64N(span)))}, nil
		}))
	if err != nil {
		return fmt.Errorf("golden: copy customer_interactions: %w", err)
	}
	if err := simple(ctx, conn, fmt.Sprintf("SELECT setval('customer_interactions_id_seq', %d, true)", max(opts.Interactions, 1))); err != nil {
		return err
	}
	// VACUUM cannot run in the implicit transaction of a multi-statement query.
	for _, t := range []string{"customers", "customer_interactions"} {
		if err := simple(ctx, conn, "VACUUM ANALYZE "+t); err != nil {
			return err
		}
	}
	return nil
}

func simple(ctx context.Context, conn *pgx.Conn, sql string) error {
	_, err := conn.PgConn().Exec(ctx, sql).ReadAll()
	return err
}
