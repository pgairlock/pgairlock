package rehearse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// columns returns the live columns of table ordered by name, and its primary-key columns.
func columns(ctx context.Context, c *pgx.Conn, table string) (cols, pk []string, err error) {
	rows, err := c.Query(ctx, `SELECT a.attname FROM pg_attribute a WHERE a.attrelid = $1::regclass
		AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attname`, ident(table))
	if err != nil {
		return nil, nil, err
	}
	if cols, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return nil, nil, err
	}
	rows, err = c.Query(ctx, `SELECT a.attname FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		WHERE i.indrelid = $1::regclass AND i.indisprimary ORDER BY array_position(i.indkey, a.attnum)`, ident(table))
	if err != nil {
		return nil, nil, err
	}
	pk, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return cols, pk, err
}

func intersect(a, b []string) []string {
	var out []string
	for _, x := range a {
		if slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

// checksum implements the rehearsal spec's single checksum definition over
// the compared columns: columns ordered by name, each value encoded as
// quote_nullable(col::text) (NULL and the empty string differ), joined with a comma, rows
// ordered by primary key (or by the encoded row when there is none), sha256
// over the rows each terminated by a newline. Rows are hashed as they stream.
func checksum(ctx context.Context, c *pgx.Conn, rel string, cols, pk []string) (int64, string, error) {
	enc := "''"
	if len(cols) > 0 {
		parts := make([]string, len(cols))
		for i, col := range cols {
			parts[i] = "quote_nullable(" + pgx.Identifier{col}.Sanitize() + "::text)"
		}
		enc = "concat_ws(','," + strings.Join(parts, ",") + ")"
	}
	order := "1"
	if len(pk) > 0 {
		q := make([]string, len(pk))
		for i, k := range pk {
			q[i] = pgx.Identifier{k}.Sanitize()
		}
		order = strings.Join(q, ",")
	}
	rows, err := c.Query(ctx, "SELECT "+enc+" FROM "+rel+" ORDER BY "+order, pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	h := sha256.New()
	var n int64
	var line string
	for rows.Next() {
		if err := rows.Scan(&line); err != nil {
			return 0, "", err
		}
		h.Write([]byte(line))
		h.Write([]byte{'\n'})
		n++
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	return n, "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// droppedMarker encodes a lost column on the after side. quote_nullable never
// returns it (its output is NULL or a quoted literal), so a lost populated
// column always changes the checksum.
const droppedMarker = "'<dropped>'"

func quoted(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = pgx.Identifier{n}.Sanitize()
	}
	return out
}

func enc(name string) string { return "quote_nullable(" + pgx.Identifier{name}.Sanitize() + "::text)" }

// identityExprs builds the before and after value expressions in identity
// order, and the row order of each side: the primary key (through the
// identity map on the after side), or, when a key column is not compared
// (lost, recreated or declared changed), the encoded row on both sides, so
// the two checksums are never ordered differently.
func identityExprs(maps []colMap, pk []string) (before, after, beforeOrder, afterOrder []string) {
	byBefore := map[string]colMap{}
	for _, m := range maps {
		before = append(before, enc(m.Before))
		if m.State == colLost {
			after = append(after, droppedMarker)
		} else {
			after = append(after, enc(m.After))
		}
		byBefore[m.Before] = m
	}
	for _, k := range pk {
		m, ok := byBefore[k]
		if !ok || m.State != colKept {
			return before, after, nil, nil
		}
		afterOrder = append(afterOrder, pgx.Identifier{m.After}.Sanitize())
	}
	return before, after, quoted(pk), afterOrder
}

// checksumExprs is checksum over prepared value expressions and order (empty order: the encoded row).
func checksumExprs(ctx context.Context, c *pgx.Conn, rel string, exprs, order []string) (int64, string, error) {
	row := "''"
	if len(exprs) > 0 {
		row = "concat_ws(','," + strings.Join(exprs, ",") + ")"
	}
	by := "1"
	if len(order) > 0 {
		by = strings.Join(order, ",")
	}
	rows, err := c.Query(ctx, "SELECT "+row+" FROM "+rel+" ORDER BY "+by, pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	h := sha256.New()
	var n int64
	var line string
	for rows.Next() {
		if err := rows.Scan(&line); err != nil {
			return 0, "", err
		}
		h.Write([]byte(line))
		h.Write([]byte{'\n'})
		n++
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	return n, "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// schemaSHA fingerprints the user schema of the clone (tables, columns, types).
func schemaSHA(ctx context.Context, c *pgx.Conn) string {
	var s string
	_ = c.QueryRow(ctx, `SELECT coalesce(string_agg(table_schema || '.' || table_name || '.' || column_name || ':' || data_type, ','
		ORDER BY table_schema, table_name, column_name), '') FROM information_schema.columns
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')`).Scan(&s)
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}
