package pga012_test

import (
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

const (
	create = `CREATE TABLE "orders" ("id" BIGINT NOT NULL, "customerId" BIGINT, CONSTRAINT "orders_pkey" PRIMARY KEY ("id"));`
	alter  = `ALTER TABLE "orders" ADD CONSTRAINT "f" FOREIGN KEY ("customerId") REFERENCES "customers"("id") ON DELETE SET NULL ON UPDATE CASCADE;`
	noTx   = parse.NoTransactionHeader + "\n"
)

func flagged(p plan.Plan) bool {
	for _, f := range lint.Run(p, lint.Rules()) {
		if f.Rule == "PGA012" {
			return true
		}
	}
	return false
}

// An unqualified CREATE TABLE and a later unqualified ALTER TABLE of the same
// name mean the same table, whatever the search_path is, while nothing in
// between can change what the name resolves to. Anything unsure stays flagged.
func TestUnqualifiedNewTable(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		want      bool
	}{
		{"prisma", create + "\nCREATE TABLE \"customers\" (\"id\" BIGINT);\nCREATE UNIQUE INDEX \"k\" ON \"orders\"(\"customerId\");\n" + alter, false},
		{"unquoted, other case", "CREATE TABLE Orders (id int); ALTER TABLE ONLY orders ADD FOREIGN KEY (id) REFERENCES c (id);", false},
		{"two keys", create + alter + `ALTER TABLE "orders" ADD CONSTRAINT "g" FOREIGN KEY ("id") REFERENCES "shops"("id");`, false},
		{"lock_timeout", create + "SET lock_timeout = '1s';" + alter, false},
		{"other table dropped", create + "DROP TABLE old CASCADE;" + alter, false},
		{"search_path before both", "SET search_path = app;" + create + alter, false},
		{"no-transaction file", noTx + create + alter, false},

		{"existing table", alter, true},
		{"other table created", "CREATE TABLE other (id int);" + alter, true},
		{"created after", alter + create, true},
		{"if not exists", `CREATE TABLE IF NOT EXISTS "orders" ("id" BIGINT);` + alter, true},
		{"quoted name differs in case", "CREATE TABLE Orders (id int);" + `ALTER TABLE "Orders" ADD FOREIGN KEY (id) REFERENCES c (id);`, true},
		{"create qualified, inline key unqualified", "CREATE TABLE public.orders (id int REFERENCES c (id));" + alter, true},
		{"alter qualified, reference unqualified", create + `ALTER TABLE public.orders ADD FOREIGN KEY (id) REFERENCES c (id);`, true},
		{"catalog name", "CREATE TABLE pg_class (id int); ALTER TABLE pg_class ADD FOREIGN KEY (id) REFERENCES c (id);", true},
		{"SET search_path", create + "SET search_path = app;" + alter, true},
		{"SET LOCAL search_path", create + "SET LOCAL search_path = app;" + alter, true},
		{"RESET search_path", create + "RESET search_path;" + alter, true},
		{"RESET ALL", create + "RESET ALL;" + alter, true},
		{"SET SCHEMA", create + "SET SCHEMA 'app';" + alter, true},
		{"set_config", create + "SELECT set_config('search_path', 'app', false);" + alter, true},
		{"DISCARD ALL", create + "DISCARD ALL;" + alter, true},
		{"SET ROLE", create + "SET ROLE app;" + alter, true},
		{"SET SESSION AUTHORIZATION", create + "SET SESSION AUTHORIZATION app;" + alter, true},
		{"table dropped", create + `DROP TABLE "orders";` + alter, true},
		{"table dropped, qualified", create + `DROP TABLE app."orders";` + alter, true},
		{"table renamed", create + `ALTER TABLE "orders" RENAME TO "o2";` + alter, true},
		{"schema renamed", create + "ALTER SCHEMA app RENAME TO old;" + alter, true},
		{"table moved", create + `ALTER TABLE "orders" SET SCHEMA app;` + alter, true},
		{"DO block", create + "DO $$ BEGIN PERFORM 1; END $$;" + alter, true},
		{"function call", create + "SELECT f();" + alter, true},
		{"function in an index", create + "CREATE INDEX ON customers (f(id));" + alter, true},
		{"function in a default", create + "ALTER TABLE customers ADD COLUMN n int DEFAULT f();" + alter, true},
		{"rows inserted", create + `INSERT INTO "orders" SELECT 1, 1;` + alter, true},
		{"partition attached", create + `ALTER TABLE "orders" ATTACH PARTITION old DEFAULT;` + alter, true},
		{"rolled back", noTx + "BEGIN;" + create + "ROLLBACK;" + alter, true},
		{"SET LOCAL ends at COMMIT", noTx + "BEGIN; SET LOCAL search_path = app;" + create + "COMMIT;" + alter, true},
		{"unparsable statement", create + "\nNOT SQL;\n" + alter, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := flagged(plan.Build(parse.ParseFile("test.sql", tc.sql))); got != tc.want {
				t.Errorf("flagged %v, want %v", got, tc.want)
			}
		})
	}
}

// State does not carry over from one migration file, or from one transaction,
// to the next: a SET LOCAL search_path ends with its transaction.
func TestUnqualifiedNewTableSegments(t *testing.T) {
	seg := func(tx bool, path string, sqls ...string) script.Segment {
		s := script.Segment{Tx: tx}
		for _, sql := range sqls {
			s.Batches = append(s.Batches, script.Parse(script.IssuerMigration, path, path, 1, sql))
		}
		return s
	}
	for _, tc := range []struct {
		name string
		segs []script.Segment
		want bool
	}{
		{"one call outside a transaction (Prisma)", []script.Segment{seg(false, "a", create+alter)}, false},
		{"two calls in one transaction", []script.Segment{seg(true, "a", create, alter)}, false},
		{"two transactions of one file", []script.Segment{seg(true, "a", create), seg(true, "a", alter)}, true},
		{"implicit transaction ended", []script.Segment{seg(false, "a", "SET LOCAL search_path = app;"+create, alter)}, true},
		{"two files", []script.Segment{seg(false, "a", create), seg(false, "b", alter)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := flagged(plan.BuildScript(script.Script{Segments: tc.segs}, plan.Options{})); got != tc.want {
				t.Errorf("flagged %v, want %v", got, tc.want)
			}
		})
	}
}
