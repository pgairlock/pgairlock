//go:build integration

package pga011_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The scan elision PGA011's advice relies on (PostgreSQL 12+) holds on every
// supported major, 14 to 18.
func TestValidatedCheckSkipsScan(t *testing.T) {
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN required")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "127.0.0.1" && cfg.Host != "localhost" && cfg.Host != "::1" {
		t.Fatal("only a local (loopback) lab is allowed")
	}
	var notices []string
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) { notices = append(notices, n.Message) }
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var version int
	if err := conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if major := version / 10000; major < 14 || major > 18 {
		t.Fatalf("need a supported PostgreSQL (14 to 18), got %d", version)
	}
	// Temporary objects are session-local and cleaned even on assertion failure.
	exec("SET client_min_messages = debug1; CREATE TEMP TABLE pga011_lab(id int); INSERT INTO pga011_lab SELECT generate_series(1,1000)")
	if _, err := conn.Exec(ctx, "ALTER TABLE pga011_lab ADD COLUMN bad int NOT NULL"); err == nil || !strings.Contains(err.Error(), "contains null values") {
		t.Fatalf("unsafe ADD: %v", err)
	}
	// Negative control: a direct SET has no check-based scan-elision diagnostic.
	notices = nil
	exec("ALTER TABLE pga011_lab ALTER COLUMN id SET NOT NULL")
	skipped := func() bool {
		for _, n := range notices {
			if strings.Contains(n, "sufficient to prove") && strings.Contains(n, "nulls") {
				return true
			}
		}
		return false
	}
	if skipped() {
		t.Fatalf("negative control unexpectedly skipped: %v", notices)
	}
	exec("ALTER TABLE pga011_lab ADD COLUMN value int")
	for start := 1; start <= 1000; start += 100 {
		if _, err := conn.Exec(ctx, "UPDATE pga011_lab SET value=id WHERE id >= $1 AND id < $2", start, start+100); err != nil {
			t.Fatal(err)
		}
	}
	exec("ALTER TABLE pga011_lab ADD CONSTRAINT value_nn CHECK (value IS NOT NULL) NOT VALID")
	exec("ALTER TABLE pga011_lab VALIDATE CONSTRAINT value_nn")
	notices = nil
	exec("BEGIN; ALTER TABLE pga011_lab ALTER COLUMN value SET NOT NULL")
	if !skipped() {
		t.Fatalf("no scan-elision diagnostic: %v", notices)
	}
	t.Logf("PG%d: %v", version, notices)
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_locks WHERE pid=pg_backend_pid() AND relation='pga011_lab'::regclass AND mode='AccessExclusiveLock' AND granted)").Scan(&locked); err != nil || !locked {
		t.Fatalf("ACCESS EXCLUSIVE remains: %v, %v", locked, err)
	}
	exec("COMMIT; ALTER TABLE pga011_lab DROP CONSTRAINT value_nn")
	if _, err := conn.Exec(ctx, "INSERT INTO pga011_lab VALUES (1001, NULL)"); err == nil {
		t.Fatal("NOT NULL must remain after dropping check")
	}
}
