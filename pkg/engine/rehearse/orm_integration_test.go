//go:build integration

package rehearse

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/drizzle"
	"github.com/pgairlock/pgairlock/pkg/engine/source/prisma"
)

// M-AC1: a Drizzle (node-postgres) project whose pending migration has a
// CREATE INDEX CONCURRENTLY fails with 25001, as drizzle-kit 0.31.11 /
// drizzle-orm 0.45.4 fail it; the same SQL as a pgairlock no-transaction
// file succeeds.
func TestAdapterDrizzle_TransactionMode(t *testing.T) {
	ctx := context.Background()
	r, err := drizzle.Adapter{}.Load(source.Options{Dir: filepath.Join("..", "source", "drizzle", "testdata", "cic", "drizzle")})
	if err != nil {
		t.Fatal(err)
	}
	conn := scratchDBNamed(t, "pgairlock_clone_it_drizzle_cic")
	m := migrate(ctx, conn, plan.BuildScript(r.Script, plan.Options{}))
	if m.Completed || m.SQLState != "25001" || m.Origin != "0001_index_account.sql:2" {
		t.Fatalf("%+v, want 25001 at 0001_index_account.sql:2", m)
	}
	// The whole run rolled back, as Drizzle's single transaction does.
	var n int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM pg_class WHERE relname = 'ledger'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("ledger exists after the failed run (%d, %v)", n, err)
	}

	conn = scratchDBNamed(t, "pgairlock_clone_it_drizzle_file")
	text := parse.NoTransactionHeader + "\n" + `CREATE TABLE "ledger" ("id" serial PRIMARY KEY NOT NULL, "account" text NOT NULL);
ALTER TABLE "ledger" ADD COLUMN "memo" text;
CREATE INDEX CONCURRENTLY "ledger_account_idx" ON "ledger" USING btree ("account");
`
	if m := migrate(ctx, conn, plan.Build(parse.ParseFile("V1__cic.sql", text))); !m.Completed {
		t.Fatalf("no-transaction file: %+v", m)
	}
}

// M-AC2: Prisma 7.3 sends a file as one call (one implicit transaction),
// 7.4+ one call per statement; behaviour checked with prisma 7.3.0, 7.4.0 and
// 7.10.1 (testdata README).
func TestAdapterPrisma_TransactionMode(t *testing.T) {
	ctx := context.Background()
	td := filepath.Join("..", "source", "prisma", "testdata")
	cases := []struct {
		name, dir, version string
		completed          bool
		origin             string
		executed           int
	}{
		{name: "alone_7_3", dir: "cic_alone", version: "7.3.0", completed: true, executed: 2},
		{name: "mixed_7_3", dir: "cic_mixed", version: "7.3.0", origin: "20261202083225_index_account/migration.sql:5", executed: 1},
		{name: "mixed_7_10", dir: "cic_mixed", version: "7.10.1", completed: true, executed: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := prisma.Adapter{}.Load(source.Options{Dir: filepath.Join(td, c.dir), ToolVersion: c.version})
			if err != nil {
				t.Fatal(err)
			}
			conn := scratchDBNamed(t, "pgairlock_clone_it_prisma_"+c.name)
			m := migrate(ctx, conn, plan.BuildScript(r.Script, plan.Options{}))
			if m.Completed != c.completed || m.Executed != c.executed || (!c.completed && (m.SQLState != "25001" || m.Origin != c.origin)) {
				t.Fatalf("%+v, want completed=%v executed=%d origin=%q", m, c.completed, c.executed, c.origin)
			}
			if !c.completed { // the implicit transaction rolled the ALTER back
				var n int
				if err := conn.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE column_name = 'memo'`).Scan(&n); err != nil || n != 0 {
					t.Fatalf("memo column exists after the failed call (%d, %v)", n, err)
				}
			}
		})
	}
}
