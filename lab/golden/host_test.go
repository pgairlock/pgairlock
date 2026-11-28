package golden

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func parse(t *testing.T, dsn string) *pgx.ConnConfig {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCheckLabConfigAccepts(t *testing.T) {
	for _, dsn := range []string{
		DefaultDSN,
		"postgres://postgres:lab@localhost:55432/postgres?sslmode=disable",
		"postgres://postgres:lab@127.0.0.1:55432/postgres", // sslmode=prefer adds a same-host fallback
		"host=127.0.0.1,localhost port=55432 user=postgres dbname=postgres",
	} {
		if err := CheckLabConfig(parse(t, dsn), DefaultLabPort); err != nil {
			t.Errorf("%s: %v", dsn, err)
		}
	}
	// An explicit lab port override (CI services) is accepted for that port only.
	ci := parse(t, "postgres://postgres:lab@localhost:5432/postgres?sslmode=disable")
	if err := CheckLabConfig(ci, 5432); err != nil {
		t.Errorf("explicit port override: %v", err)
	}
}

func TestCheckLabConfigRejects(t *testing.T) {
	cases := map[string]string{
		"remote host":       "postgres://postgres:lab@10.0.0.5:55432/postgres?sslmode=disable",
		"remote name":       "postgres://postgres:lab@db.example.com:55432/postgres?sslmode=disable",
		"another port":      "postgres://postgres:lab@127.0.0.1:5432/postgres?sslmode=disable",
		"remote fallback":   "host=127.0.0.1,db.example.com port=55432 user=postgres dbname=postgres sslmode=disable",
		"fallback port":     "host=127.0.0.1,127.0.0.1 port=55432,5433 user=postgres dbname=postgres sslmode=disable",
		"not maintenance":   "postgres://postgres:lab@127.0.0.1:55432/app?sslmode=disable",
		"unix socket":       "host=/var/run/postgresql port=55432 user=postgres dbname=postgres",
		"ipv6 not accepted": "postgres://postgres:lab@[::1]:55432/postgres?sslmode=disable",
	}
	for name, dsn := range cases {
		if err := CheckLabConfig(parse(t, dsn), DefaultLabPort); err == nil {
			t.Errorf("%s: accepted %s", name, dsn)
		}
	}
}

func TestLabPort(t *testing.T) {
	t.Setenv("PGAIRLOCK_LAB_PORT", "")
	if p, err := LabPort(0); err != nil || p != DefaultLabPort {
		t.Fatalf("default: %d %v", p, err)
	}
	t.Setenv("PGAIRLOCK_LAB_PORT", "5432")
	if p, err := LabPort(0); err != nil || p != 5432 {
		t.Fatalf("env: %d %v", p, err)
	}
	if p, err := LabPort(6000); err != nil || p != 6000 {
		t.Fatalf("flag wins: %d %v", p, err)
	}
	t.Setenv("PGAIRLOCK_LAB_PORT", "nope")
	if _, err := LabPort(0); err == nil {
		t.Fatal("invalid env port accepted")
	}
}
