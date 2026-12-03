package rehearse

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/pkg/engine/clone"
	"github.com/pgairlock/pgairlock/pkg/engine/pgcancel"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// HistoryClonePrefix starts the name of every clone ReadHistory creates.
const HistoryClonePrefix = clone.Prefix + "history_"

// ReadHistory reads a migration tool's history table (--pending history) from
// a disposable clone of template, never from the template itself (which keeps
// ALLOW_CONNECTIONS false): it takes the lab's clone lease, creates the
// clone, reads the table in a read-only transaction as admin and drops the
// clone on every exit, then releases the lease. admin is a connection to the
// lab's maintenance database that the caller has checked is the lab (the lab
// guard runs before connecting). A missing table means nothing is applied.
// tune may adjust the lease (tests).
func ReadHistory(ctx context.Context, admin *pgx.Conn, template string, table source.HistoryTable, tune func(*clone.Config)) (source.History, error) {
	h := source.History{Table: table}
	read, ok := historyReaders[table.Tool]
	if !ok {
		return h, fmt.Errorf("rehearse: reading the %s history table is not supported", table.Tool)
	}
	cfg := labLease(admin, fmt.Sprintf("history-%d", time.Now().UnixNano()))
	if tune != nil {
		tune(&cfg)
	}
	name := HistoryClonePrefix + strconv.FormatInt(time.Now().UnixNano(), 36)
	err := clone.WithLease(ctx, cfg, func(ctx context.Context, l *clone.Lease) (err error) {
		if _, err := l.CreateClone(ctx, template, name); err != nil {
			return fmt.Errorf("rehearse: history clone: %w", err)
		}
		defer func() {
			if derr := l.DropClone(context.Background(), name); derr != nil {
				err = errors.Join(err, fmt.Errorf("rehearse: drop history clone %s: %w", name, derr))
			}
		}()
		return l.Step(ctx, func(ctx context.Context, _ *pgx.Conn) error {
			cc := pgcancel.Server(admin.Config().Copy())
			cc.Database = name
			c, err := pgx.ConnectConfig(ctx, cc)
			if err != nil {
				return err
			}
			defer c.Close(context.Background())
			return read(ctx, c, &h)
		})
	})
	if err != nil {
		return source.History{}, err
	}
	return h, nil
}

func readFlyway(ctx context.Context, c *pgx.Conn, h *source.History) error {
	tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	ident := pgx.Identifier{h.Table.Schema, h.Table.Table}.Sanitize()
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", ident).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		h.Missing = true
		// Flyway's PostgreSQLSchema.doEmpty at flyway-13.13.0: tables, views,
		// sequences, TOAST, non-array/composite types and functions that no
		// extension owns (review of #305).
		err := tx.QueryRow(ctx, `SELECT EXISTS (
    SELECT c.oid FROM pg_catalog.pg_class c
    JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
    LEFT JOIN pg_catalog.pg_depend d ON d.objid = c.oid AND d.deptype = 'e'
    WHERE n.nspname = $1 AND d.objid IS NULL AND c.relkind IN ('r', 'v', 'S', 't')
  UNION ALL
    SELECT t.oid FROM pg_catalog.pg_type t
    JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace
    LEFT JOIN pg_catalog.pg_depend d ON d.objid = t.oid AND d.deptype = 'e'
    WHERE n.nspname = $1 AND d.objid IS NULL AND t.typcategory NOT IN ('A', 'C')
  UNION ALL
    SELECT p.oid FROM pg_catalog.pg_proc p
    JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
    LEFT JOIN pg_catalog.pg_depend d ON d.objid = p.oid AND d.deptype = 'e'
    WHERE n.nspname = $1 AND d.objid IS NULL)`, h.Table.Schema).Scan(&h.NonEmptySchema)
		return err
	}
	rows, err := tx.Query(ctx, "SELECT installed_rank, coalesce(version, ''), description, type, script, checksum, success FROM "+ident+" ORDER BY installed_rank")
	if err != nil {
		return fmt.Errorf("rehearse: read %s: %w", h.Table, err)
	}
	h.Flyway, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (source.FlywayApplied, error) {
		var a source.FlywayApplied
		err := r.Scan(&a.InstalledRank, &a.Version, &a.Description, &a.Type, &a.Script, &a.Checksum, &a.Success)
		return a, err
	})
	if err != nil {
		return fmt.Errorf("rehearse: read %s: %w", h.Table, err)
	}
	return nil
}
