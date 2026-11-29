// Package storetest creates a fresh, empty Postgres database per test on the
// server named by PGAIRLOCK_TEST_DSN (the local lab or a CI service). Tests
// are skipped when the variable is unset.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// EnvDSN names the environment variable holding the admin DSN of the test server.
const EnvDSN = "PGAIRLOCK_TEST_DSN"

// EnvRequireDB, set to "1" (CI), turns a missing EnvDSN from a skip into a
// failure, so a misconfigured integration job cannot pass by skipping.
const EnvRequireDB = "PGAIRLOCK_REQUIRE_DB"

// NewDatabase creates database pgairlock_test_<random>, drops it when the test
// ends, and returns a DSN pointing at it.
func NewDatabase(t testing.TB) string {
	t.Helper()
	admin := os.Getenv(EnvDSN)
	if admin == "" {
		if os.Getenv(EnvRequireDB) == "1" {
			t.Fatalf("%s not set, and %s=1 requires a database", EnvDSN, EnvRequireDB)
		}
		t.Skipf("%s not set", EnvDSN)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect %s: %v", EnvDSN, err)
	}
	defer conn.Close(ctx)

	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	name := "pgairlock_test_" + hex.EncodeToString(b)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c, err := pgx.Connect(ctx, admin)
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database %s: %v", name, err)
		}
	})

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("%s must be a URL DSN: %v", EnvDSN, err)
	}
	u.Path = "/" + name
	return u.String()
}
