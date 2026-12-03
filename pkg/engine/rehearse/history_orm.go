package rehearse

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// historyReaders read a tool's history table (source.HistoryTable.Tool).
var historyReaders = map[string]func(context.Context, *pgx.Conn, *source.History) error{
	"flyway": readFlyway,
	"prisma": func(ctx context.Context, c *pgx.Conn, h *source.History) error {
		return readORM(ctx, c, h, "", func(tx pgx.Tx, table string) error {
			rows, err := tx.Query(ctx, "SELECT migration_name, finished_at IS NOT NULL, rolled_back_at IS NOT NULL FROM "+table+" ORDER BY started_at, id")
			if err != nil {
				return err
			}
			h.Prisma, err = pgx.CollectRows(rows, pgx.RowToStructByPos[source.PrismaApplied])
			return err
		})
	},
	"drizzle": func(ctx context.Context, c *pgx.Conn, h *source.History) error {
		return readORM(ctx, c, h, "id integer,hash text,created_at bigint", func(tx pgx.Tx, table string) error {
			rows, err := tx.Query(ctx, "SELECT created_at FROM "+table+" ORDER BY id")
			if err != nil {
				return err
			}
			h.Drizzle, err = pgx.CollectRows(rows, pgx.RowTo[*int64])
			return err
		})
	},
}

// readORM finds h.Table and every other table with its name or with exactly
// these columns (History.Others), then reads h.Table. When it is missing,
// NonEmptySchema says whether any schema holds tables, PostGIS's own aside:
// Prisma checks the schemas its datasource names, which pgairlock cannot read
// (prisma-engines 7.10.1, postgres.rs L398-L440, schema_differ.rs L27-L38).
func readORM(ctx context.Context, c *pgx.Conn, h *source.History, columns string, read func(tx pgx.Tx, table string) error) error {
	return pgx.BeginTxFunc(ctx, c, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT n.nspname, c.relname,
  c.relname = $1 OR coalesce($2 = (SELECT string_agg(a.attname || ' ' || format_type(a.atttypid, NULL), ',' ORDER BY a.attnum)
    FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped), false) -- a table may have no columns
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND n.nspname NOT IN ('pg_catalog', 'information_schema')
  AND lower(c.relname) NOT IN ('spatial_ref_sys', 'geometry_columns', 'geography_columns', 'raster_columns', 'raster_overviews')
ORDER BY 1, 2`, h.Table.Table, columns)
		if err != nil {
			return err
		}
		h.Missing = true
		var t source.HistoryTable
		var candidate bool
		if _, err := pgx.ForEachRow(rows, []any{&t.Schema, &t.Table, &candidate}, func() error {
			switch {
			case t.String() == h.Table.String():
				h.Missing = false
			case candidate:
				h.Others = append(h.Others, t.String())
			}
			h.NonEmptySchema = true
			return nil
		}); err != nil {
			return err
		}
		if !h.Missing {
			h.NonEmptySchema = false // only meaningful with Missing
			if err := read(tx, pgx.Identifier{h.Table.Schema, h.Table.Table}.Sanitize()); err != nil {
				return fmt.Errorf("rehearse: read %s: %w", h.Table, err)
			}
		}
		return nil
	})
}
