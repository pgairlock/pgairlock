//go:build integration

package golden_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

// digest returns an order-stable hash of both lab tables.
func digest(t *testing.T, admin *pgx.Conn, db string) string {
	t.Helper()
	ctx := context.Background()
	// The template refuses connections; allow them briefly to read it.
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+db+" ALLOW_CONNECTIONS true"); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "ALTER DATABASE "+db+" ALLOW_CONNECTIONS false")
	cfg := admin.Config().Copy()
	cfg.Database = db
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	// Discover every generated table so a future table cannot silently lack a sentinel.
	rows, err := c.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) < 2 {
		t.Fatalf("lab tables = %v, want at least both current tables", tables)
	}
	for _, table := range tables {
		var count int
		if err := c.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{"public", table}.Sanitize()+" WHERE id = $1", golden.SentinelID).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s sentinel rows = %d (%v), want 1", table, count, err)
		}
	}
	var h string
	err = c.QueryRow(ctx, `SELECT md5(
		(SELECT string_agg(c::text, '|' ORDER BY id) FROM customers c) ||
		(SELECT string_agg(i::text, '|' ORDER BY id) FROM customer_interactions i))`).Scan(&h)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestMain(m *testing.M) { labtest.Main(m) }

// An interrupted build (database exists but is not yet a template) is rebuilt;
// a complete template is reused as is.
func TestEnsureTemplateRebuildsIncompleteAndReusesComplete(t *testing.T) {
	dsn := labtest.DSN(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	opts := golden.Options{Database: "pgairlock_golden_ensure", Customers: 10, Interactions: 100, Seed: 1}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "ALTER DATABASE pgairlock_golden_ensure IS_TEMPLATE false")
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS pgairlock_golden_ensure")
	})
	_, _ = admin.Exec(ctx, "ALTER DATABASE pgairlock_golden_ensure IS_TEMPLATE false")
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS pgairlock_golden_ensure")
	// Simulate an interrupted build: an empty, non-template database.
	if _, err := admin.Exec(ctx, "CREATE DATABASE pgairlock_golden_ensure"); err != nil {
		t.Fatal(err)
	}
	if err := golden.EnsureTemplate(ctx, admin, opts); err != nil {
		t.Fatal(err)
	}
	var oid1 uint32
	var tmpl bool
	if err := admin.QueryRow(ctx, `SELECT oid, datistemplate FROM pg_database WHERE datname = $1`, opts.Database).Scan(&oid1, &tmpl); err != nil || !tmpl {
		t.Fatalf("incomplete database not rebuilt as a template: %v %v", tmpl, err)
	}
	if err := golden.EnsureTemplate(ctx, admin, opts); err != nil {
		t.Fatal(err)
	}
	var oid2 uint32
	_ = admin.QueryRow(ctx, `SELECT oid FROM pg_database WHERE datname = $1`, opts.Database).Scan(&oid2)
	if oid1 != oid2 {
		t.Fatal("a complete template was rebuilt instead of reused")
	}
}

func TestGenerateIsDeterministicAndTemplate(t *testing.T) {
	dsn := labtest.DSN(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)

	opts := golden.Options{Database: "pgairlock_golden_det", Customers: 200, Interactions: 2000, Seed: 7, Force: true}
	if _, err := golden.Generate(ctx, admin, opts); err != nil {
		t.Fatal(err)
	}
	var isTemplate, allow bool
	if err := admin.QueryRow(ctx, `SELECT datistemplate, datallowconn FROM pg_database WHERE datname = $1`, opts.Database).Scan(&isTemplate, &allow); err != nil {
		t.Fatal(err)
	}
	if !isTemplate || allow {
		t.Fatalf("datistemplate=%v datallowconn=%v, want true/false", isTemplate, allow)
	}
	h1 := digest(t, admin, opts.Database)

	noForce := opts
	noForce.Force = false
	if _, err := golden.Generate(ctx, admin, noForce); !errors.Is(err, golden.ErrExists) {
		t.Fatalf("without force: err = %v, want ErrExists", err)
	}
	if _, err := golden.Generate(ctx, admin, opts); err != nil {
		t.Fatal(err)
	}
	if h2 := digest(t, admin, opts.Database); h1 != h2 {
		t.Fatalf("same seed produced different data: %s vs %s", h1, h2)
	}
	other := opts
	other.Seed = 8
	if _, err := golden.Generate(ctx, admin, other); err != nil {
		t.Fatal(err)
	}
	if h3 := digest(t, admin, opts.Database); h3 == h1 {
		t.Fatal("different seed produced identical data")
	}
	_, _ = admin.Exec(ctx, "ALTER DATABASE pgairlock_golden_det IS_TEMPLATE false")
	_, _ = admin.Exec(ctx, "DROP DATABASE pgairlock_golden_det")
}
