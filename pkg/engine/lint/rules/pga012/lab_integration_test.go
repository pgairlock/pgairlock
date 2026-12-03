//go:build integration

package pga012_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The server behavior PGA012 and its advice rely on: which foreign keys are
// validated when added, and how a partitioned table gets one without a scan.
func TestForeignKeyValidation(t *testing.T) {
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
	scanned := false
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		scanned = scanned || strings.Contains(n.Message, "validating foreign key constraint")
	}
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	// Temporary objects are session-local and cleaned even on assertion failure.
	if _, err := conn.Exec(ctx, `SET client_min_messages = debug1;
		CREATE TEMP TABLE p (id bigint PRIMARY KEY); INSERT INTO p SELECT generate_series(1, 100);
		CREATE TEMP TABLE c (id bigint, pid bigint); INSERT INTO c SELECT g, g FROM generate_series(1, 100) g;
		CREATE TEMP TABLE pt (id bigint, pid bigint) PARTITION BY RANGE (id);
		CREATE TEMP TABLE pt1 PARTITION OF pt FOR VALUES FROM (0) TO (1000); INSERT INTO pt SELECT * FROM c`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sql  string
		scan bool
	}{
		{"ALTER TABLE c ADD CONSTRAINT f FOREIGN KEY (pid) REFERENCES p (id)", true},
		{"ALTER TABLE c ADD COLUMN a bigint REFERENCES p (id)", false},
		{"ALTER TABLE c ADD COLUMN b bigint DEFAULT 1 REFERENCES p (id)", true},
		{"ALTER TABLE c ADD CONSTRAINT g FOREIGN KEY (pid) REFERENCES p (id) NOT VALID", false},
		{"ALTER TABLE c VALIDATE CONSTRAINT g", true},
		// The partition procedure of doc.md for versions before 18.
		{"ALTER TABLE pt1 ADD CONSTRAINT x FOREIGN KEY (pid) REFERENCES p (id) NOT VALID", false},
		{"ALTER TABLE pt1 VALIDATE CONSTRAINT x", true},
		{"ALTER TABLE pt ADD CONSTRAINT x FOREIGN KEY (pid) REFERENCES p (id)", false},
	} {
		scanned = false
		if _, err := conn.Exec(ctx, tc.sql); err != nil {
			t.Fatalf("%s: %v", tc.sql, err)
		}
		if scanned != tc.scan {
			t.Errorf("%s: scanned %v, want %v", tc.sql, scanned, tc.scan)
		}
	}
	var version int
	if err := conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, "ALTER TABLE pt ADD CONSTRAINT y FOREIGN KEY (id) REFERENCES p (id) NOT VALID")
	if accepted := err == nil; accepted != (version >= 180000) {
		t.Errorf("server %d: NOT VALID foreign key on a partitioned table: %v", version, err)
	}
}
