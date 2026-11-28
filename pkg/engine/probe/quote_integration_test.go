//go:build integration

package probe_test

import (
	"context"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/pkg/engine/probe"
)

type statementLog struct {
	mu   sync.Mutex
	sqls []string
}

func (s *statementLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	s.sqls = append(s.sqls, d.SQL)
	s.mu.Unlock()
	return ctx
}
func (s *statementLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Identifier quoting regression (#66): a migration-controlled table and column
// name with a quote, a semicolon, a comment marker and a newline cannot change
// the meaning of probe SQL. The statement log contains only the two fixed
// probe templates, the canary table survives and the sentinel row is unchanged.
func TestProbeQuotesHostileIdentifiers(t *testing.T) {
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
	const db = "pgairlock_probe_quote_it"
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{db}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)")
	})

	table := "t\"; DROP TABLE canary; --\nx"
	column := "c\"; DELETE FROM canary; --\n"
	cfg := admin.Config().Copy()
	cfg.Database = db
	setup, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	tbl, col := pgx.Identifier{"public", table}.Sanitize(), pgx.Identifier{column}.Sanitize()
	if _, err := setup.Exec(ctx, "CREATE TABLE canary (id int); INSERT INTO canary VALUES (1); "+
		"CREATE TABLE "+tbl+" (id bigint PRIMARY KEY, "+col+" text); INSERT INTO "+tbl+" VALUES (7, 'v')"); err != nil {
		t.Fatal(err)
	}

	log := &statementLog{}
	pcfg := cfg.Copy()
	pcfg.Tracer = log
	qualified := "public." + pgx.Identifier{table}.Sanitize()
	r, err := probe.StartWith(ctx, pcfg, []probe.Target{
		{Kind: probe.Read, Table: qualified, Key: 7},
		{Kind: probe.Write, Table: qualified, Key: 7, Column: column},
	}, probe.Options{Interval: 10 * time.Millisecond, StatementTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	series := r.Stop()
	for _, s := range series {
		for _, smp := range s.Samples {
			if smp.Err != nil {
				t.Fatalf("probe %s failed: %v", s.Target, smp.Err)
			}
		}
		if len(s.Samples) == 0 {
			t.Fatalf("probe %s recorded no samples", s.Target)
		}
	}

	quoted := `"(?:[^"]|"")+"`
	read := regexp.MustCompile(`\ASELECT 1 FROM ` + quoted + `\.` + quoted + ` WHERE id = \$1\z`)
	write := regexp.MustCompile(`\ABEGIN; UPDATE ` + quoted + `\.` + quoted + ` SET ` + quoted + ` = ` + quoted + ` WHERE id = 7; ROLLBACK\z`)
	rollback := regexp.MustCompile(`\AROLLBACK\z`)
	log.mu.Lock()
	sent := append([]string(nil), log.sqls...)
	log.mu.Unlock()
	if len(sent) == 0 {
		t.Fatal("statement log is empty")
	}
	for _, s := range sent {
		if !read.MatchString(s) && !write.MatchString(s) && !rollback.MatchString(s) {
			t.Errorf("probe sent a statement outside the fixed templates: %q", s)
		}
	}
	var n int
	if err := setup.QueryRow(ctx, "SELECT count(*) FROM canary").Scan(&n); err != nil || n != 1 {
		t.Fatalf("canary changed: n=%d err=%v", n, err)
	}
	var v string
	if err := setup.QueryRow(ctx, "SELECT "+col+" FROM "+tbl+" WHERE id = 7").Scan(&v); err != nil || v != "v" {
		t.Fatalf("sentinel changed: %q %v", v, err)
	}
	_ = setup.Close(ctx)
}
