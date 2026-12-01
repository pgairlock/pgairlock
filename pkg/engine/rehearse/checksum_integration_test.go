//go:build integration

package rehearse

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

// scratchDB creates a throwaway database for checksum tests and returns a connection to it.
func scratchDB(t *testing.T) *pgx.Conn {
	t.Helper()
	return scratchDBNamed(t, "pgairlock_clone_it_checksum")
}

// scratchDBNamed creates the throwaway database db and returns a connection to it.
func scratchDBNamed(t *testing.T, db string) *pgx.Conn {
	t.Helper()
	dsn := labtest.DSN(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	cfg := admin.Config().Copy()
	cfg.Database = db
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close(ctx)
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db)
	})
	return c
}

func sumOf(t *testing.T, c *pgx.Conn, table string) string {
	t.Helper()
	ctx := context.Background()
	cols, err := physicalOrder(ctx, c, table)
	if err != nil {
		t.Fatal(err)
	}
	_, pk, err := columns(ctx, c, table)
	if err != nil {
		t.Fatal(err)
	}
	// Identity by name, in the order of the first table's columns (as the correctness trial does).
	order := []string{"id", "a", "b"}
	var maps []colMap
	for _, n := range order {
		st := colLost
		for _, x := range cols {
			if x == n {
				st = colKept
			}
		}
		maps = append(maps, colMap{Before: n, After: n, State: st})
	}
	_, after, _, afterOrder := identityExprs(maps, pk)
	_, sha, err := checksumExprs(ctx, c, ident(table), after, afterOrder)
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

// R-AC16c: physical column order does not matter; NULL and the empty string differ; a dropped column never contributes.
func TestChecksum_PhysicalReorderNullEmptyDropped(t *testing.T) {
	c := scratchDB(t)
	ctx := context.Background()
	if _, err := c.PgConn().Exec(ctx, `
CREATE TABLE public.t1 (id int PRIMARY KEY, a text, b int);
CREATE TABLE public.t2 (b int, a text, id int PRIMARY KEY);
INSERT INTO public.t1 VALUES (1, 'x', 10), (2, NULL, 20), (3, '', 30);
INSERT INTO public.t2 (id, a, b) VALUES (3, '', 30), (1, 'x', 10), (2, NULL, 20);
CREATE TABLE public.t3 (id int PRIMARY KEY, a text, b int);
INSERT INTO public.t3 VALUES (1, 'x', 10), (2, '', 20), (3, '', 30);
CREATE TABLE public.t4 (id int PRIMARY KEY, a text, gone text, b int);
INSERT INTO public.t4 VALUES (1, 'x', 'p', 10), (2, NULL, 'q', 20), (3, '', 'r', 30);
ALTER TABLE public.t4 DROP COLUMN gone;`).ReadAll(); err != nil {
		t.Fatal(err)
	}
	s1, s2, s3, s4 := sumOf(t, c, "public.t1"), sumOf(t, c, "public.t2"), sumOf(t, c, "public.t3"), sumOf(t, c, "public.t4")
	if s1 != s2 {
		t.Errorf("physical reorder changed the checksum: %s vs %s", s1, s2)
	}
	if s1 == s3 {
		t.Error("NULL and '' gave the same checksum")
	}
	if s1 != s4 {
		t.Errorf("a dropped column contributed to the checksum: %s vs %s", s1, s4)
	}
}
