//go:build integration

package golden_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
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
	var h string
	err = c.QueryRow(ctx, `SELECT md5(
		(SELECT string_agg(c::text, '|' ORDER BY id) FROM customers c) ||
		(SELECT string_agg(i::text, '|' ORDER BY id) FROM customer_interactions i))`).Scan(&h)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestGenerateIsDeterministicAndTemplate(t *testing.T) {
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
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
