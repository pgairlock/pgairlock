//go:build integration

package rehearse

import (
	"context"
	"github.com/jackc/pgx/v5"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

const (
	ledgerTable = "CREATE TABLE public.ledger (id int, account int);\n"
	ledgerCIC   = "CREATE INDEX CONCURRENTLY ledger_account_idx ON public.ledger (account);\n"
)

// M-AC2b: every batch is one simple-protocol call, also outside a transaction
// segment. Two statements in one call run as one implicit transaction, so
// CREATE INDEX CONCURRENTLY fails there (25001); as two calls it succeeds.
func TestRehearseScript_BatchIsOneCall(t *testing.T) {
	ctx := context.Background()
	c := scratchDBNamed(t, "pgairlock_clone_it_script_batch")
	exists := func(relname string) bool {
		var ok bool
		if err := c.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_class WHERE relname = $1)", relname).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	one := plan.BuildScript(script.Script{Segments: []script.Segment{{Batches: []script.Batch{
		script.Parse(script.IssuerMigration, "src/Migration1.ts", "Migration1", 10, ledgerTable+ledgerCIC),
	}}}}, plan.Options{})
	m := migrate(ctx, c, one)
	if m.Completed || m.SQLState != "25001" {
		t.Fatalf("one call with CREATE INDEX CONCURRENTLY: %+v, want SQLSTATE 25001", m)
	}
	if m.Statement != 2 || m.Origin != "src/Migration1.ts:11" {
		t.Errorf("failure attributed to statement %d at %q, want 2 at src/Migration1.ts:11", m.Statement, m.Origin)
	}
	if exists("ledger") {
		t.Fatal("the implicit transaction of the failed call must roll back the table")
	}

	two := plan.BuildScript(script.Script{Segments: []script.Segment{{Batches: []script.Batch{
		script.Parse(script.IssuerMigration, "src/Migration1.ts", "Migration1", 10, ledgerTable),
		script.Parse(script.IssuerMigration, "src/Migration1.ts", "Migration1", 11, ledgerCIC),
	}}}}, plan.Options{})
	if m := migrate(ctx, c, two); !m.Completed || m.Executed != 2 || m.Planned != 2 {
		t.Fatalf("two calls: %+v, want both statements completed", m)
	}
	if !exists("ledger_account_idx") {
		t.Fatal("index not built")
	}
}

// A transaction segment with the tool's savepoint around each migration
// (MikroORM) runs: BEGIN, every batch as its own call, COMMIT. A failure in
// the second migration is attributed to its statement and origin.
func TestRehearseScript_ToolSavepointsPerMigration(t *testing.T) {
	ctx := context.Background()
	c := scratchDBNamed(t, "pgairlock_clone_it_script_savepoint")
	exists := func(relname string) bool {
		var ok bool
		if err := c.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_class WHERE relname = $1)", relname).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	tool := func(sql string) script.Batch { return script.Parse(script.IssuerTool, "", "", 1, sql) }
	run := func(second string) (plan.Plan, script.Script) {
		sc := script.Script{Segments: []script.Segment{{Tx: true, Savepoints: script.SavepointsPerMigration, Batches: []script.Batch{
			tool("savepoint trx_1"), script.Parse(script.IssuerMigration, "Migration1.ts", "Migration1", 5, ledgerTable), tool("release savepoint trx_1"),
			tool("savepoint trx_2"), script.Parse(script.IssuerMigration, "Migration2.ts", "Migration2", 7, second), tool("release savepoint trx_2"),
		}}}}
		return plan.BuildScript(sc, plan.Options{}), sc
	}

	bad, _ := run("-- index\nCREATE INDEX ledger_x_idx ON public.no_such_table (account);\n")
	m := migrate(ctx, c, bad)
	if m.Completed || m.SQLState != "42P01" || m.Statement != 5 || m.Origin != "Migration2.ts:8" {
		t.Fatalf("failing second migration: %+v, want 42P01 at statement 5, Migration2.ts:8", m)
	}
	if exists("ledger") {
		t.Fatal("the segment transaction must roll back on failure")
	}

	good, _ := run("CREATE INDEX ledger_account_idx ON public.ledger (account);\n")
	if good.Unknown() {
		t.Fatalf("tool savepoints made the plan unknown")
	}
	if m := migrate(ctx, c, good); !m.Completed || m.Planned != 6 || m.Executed != 6 {
		t.Fatalf("savepoint segment: %+v, want 6 statements completed", m)
	}
	if !exists("ledger_account_idx") {
		t.Fatal("index not built")
	}
}

// Review of #283: the server parses a whole call before running it, so a syntax
// error in statement 2 returns no results; the error position, not the count of
// completed results, names the failing statement.
func TestRehearseScript_SyntaxErrorUsesServerPosition(t *testing.T) {
	ctx := context.Background()
	c := scratchDBNamed(t, "pgairlock_clone_it_script_syntax")
	p := plan.BuildScript(script.Script{Segments: []script.Segment{{Batches: []script.Batch{
		script.Parse(script.IssuerMigration, "src/Migration1.ts", "Migration1", 20, "CREATE TABLE public.syntax_t (id int);\nSELEC 1;\n"),
	}}}}, plan.Options{})
	m := migrate(ctx, c, p)
	if m.Completed || m.SQLState != "42601" {
		t.Fatalf("syntax error: %+v, want SQLSTATE 42601", m)
	}
	if m.Statement != 2 || m.Origin != "src/Migration1.ts:21" {
		t.Errorf("failure attributed to statement %d at %q, want 2 at src/Migration1.ts:21", m.Statement, m.Origin)
	}
}

// Review of #283: an error without a server position (lock not available) in
// the second batch of a transaction segment is attributed to that batch's
// statement, even when several statements touch existing tables.
func TestRehearseScript_TxBatchFailureWithoutPosition(t *testing.T) {
	ctx := context.Background()
	c := scratchDBNamed(t, "pgairlock_clone_it_script_nowait")
	if _, err := c.Exec(ctx, "CREATE TABLE public.nowait_a (id int); CREATE TABLE public.nowait_b (id int)"); err != nil {
		t.Fatal(err)
	}
	blocker, err := pgx.ConnectConfig(ctx, c.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(ctx)
	if _, err := blocker.Exec(ctx, "BEGIN; LOCK TABLE public.nowait_b IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	defer blocker.Exec(ctx, "ROLLBACK") //nolint:errcheck
	p := plan.BuildScript(script.Script{Segments: []script.Segment{{Tx: true, Batches: []script.Batch{
		script.Parse(script.IssuerMigration, "M1.ts", "M1", 3, "ALTER TABLE public.nowait_a ADD COLUMN x int;\n"),
		script.Parse(script.IssuerMigration, "M2.ts", "M2", 7, "LOCK TABLE public.nowait_b IN ACCESS EXCLUSIVE MODE NOWAIT;\n"),
	}}}}, plan.Options{PublicSearchPath: true})
	m := migrate(ctx, c, p)
	if m.Completed || m.SQLState != "55P03" {
		t.Fatalf("NOWAIT: %+v, want SQLSTATE 55P03", m)
	}
	if m.Statement != 2 || m.Origin != "M2.ts:7" {
		t.Errorf("failure attributed to statement %d at %q, want 2 at M2.ts:7", m.Statement, m.Origin)
	}
}
