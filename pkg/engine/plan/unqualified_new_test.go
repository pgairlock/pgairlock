package plan

import (
	"slices"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
)

const (
	createOrders = `CREATE TABLE "orders" ("id" BIGINT NOT NULL, "customerId" BIGINT, CONSTRAINT "orders_pkey" PRIMARY KEY ("id"));` + "\n"
	indexOrders  = `CREATE INDEX "orders_idx" ON "orders"("customerId");`
)

// #321: an unqualified name created earlier in the same file means that new
// table, whatever the search_path is, while nothing in between can change what
// it resolves to. Nothing of it is required or measured. The statement stays
// unknown without a confirmed path, so the proof is never green through this.
func TestPlan_UnqualifiedNewTableUnconfirmedPath(t *testing.T) {
	for name, tc := range map[string]struct {
		sql      string
		subjects []string // of the last statement
	}{
		"index":                      {createOrders + indexOrders, nil},
		"foreign key, both new":      {createOrders + `CREATE TABLE "customers" ("id" BIGINT PRIMARY KEY);` + indexOrders + `ALTER TABLE "orders" ADD CONSTRAINT "f" FOREIGN KEY ("customerId") REFERENCES "customers"("id");`, nil},
		"foreign key, existing ref":  {createOrders + `ALTER TABLE "orders" ADD FOREIGN KEY ("customerId") REFERENCES "customers"("id");`, []string{"public.customers"}},
		"inline key, existing ref":   {`CREATE TABLE notes (id int, c int REFERENCES customers (id)); CREATE INDEX ON notes (c);`, nil},
		"inline key to a new table":  {createOrders + `CREATE TABLE lines (o bigint REFERENCES orders (id));`, nil},
		"lock_timeout":               {createOrders + "SET lock_timeout = '1s';" + indexOrders, nil},
		"after enum and schema":      {`CREATE SCHEMA IF NOT EXISTS "public"; CREATE TYPE "S" AS ENUM ('A');` + createOrders + indexOrders, nil},
		"search_path set before":     {"SET search_path = app;" + createOrders + indexOrders, nil},
		"no-transaction file":        {parse.NoTransactionHeader + "\n" + createOrders + indexOrders, nil},
		"explicit transaction":       {parse.NoTransactionHeader + "\nBEGIN;" + createOrders + indexOrders, nil},
		"unrelated table is dropped": {createOrders + "DROP TABLE old;" + indexOrders, nil},
	} {
		p := Build(parse.ParseFile("V.sql", tc.sql))
		s := p.Statements[len(p.Statements)-1]
		if !slices.Equal(s.Subjects, tc.subjects) || (len(tc.subjects) == 0) != (len(s.Requires) == 0) {
			t.Errorf("%s: subjects %v requires %v, want subjects %v", name, s.Subjects, s.Requires, tc.subjects)
		}
		if s.NewTable != (len(tc.subjects) == 0) {
			t.Errorf("%s: NewTable %v", name, s.NewTable)
		}
		if !s.Unknown || !slices.Contains(s.Proof().Requires, Understood) {
			t.Errorf("%s: must stay unknown without a confirmed path", name)
		}
		// A public.orders of the template is another table: it is neither
		// probed nor exempt from measurement.
		if slices.Contains(p.Subjects(), "public.orders") || slices.Contains(p.NewTables(), "public.orders") {
			t.Errorf("%s: plan subjects %v, new tables %v", name, p.Subjects(), p.NewTables())
		}
	}
}

// Every case that may make the name mean another table, or the table not new,
// keeps the table and the required attack.
func TestPlan_UnqualifiedNewTableExclusions(t *testing.T) {
	noTx := parse.NoTransactionHeader + "\n"
	for name, sql := range map[string]string{
		"existing table":            "",
		"if not exists":             `CREATE TABLE IF NOT EXISTS "orders" ("customerId" int);`,
		"other case":                "CREATE TABLE Orders2 (id int);",
		"create qualified":          `CREATE TABLE public.orders2 (id int); CREATE TABLE app.orders ("customerId" int REFERENCES c (id));`,
		"temporary table":           createOrders + `CREATE TEMP TABLE "orders" (id int);`,
		"SET search_path":           createOrders + "SET search_path = app;",
		"SET LOCAL search_path":     createOrders + "SET LOCAL search_path = app;",
		"RESET search_path":         createOrders + "RESET search_path;",
		"RESET ALL":                 createOrders + "RESET ALL;",
		"SET SCHEMA":                createOrders + "SET SCHEMA 'app';",
		"set_config":                createOrders + "SELECT set_config('search_path', 'app', false);",
		"DISCARD ALL":               createOrders + "DISCARD ALL;",
		"SET ROLE":                  createOrders + "SET ROLE app;",
		"SET SESSION AUTHORIZATION": createOrders + "SET SESSION AUTHORIZATION app;",
		"dropped":                   createOrders + `DROP TABLE "orders";`,
		"dropped, qualified":        createOrders + "DROP TABLE app.orders;",
		"dropped, cascade":          createOrders + "DROP TABLE old CASCADE;",
		"renamed":                   createOrders + `ALTER TABLE "orders" RENAME TO "o2";`,
		"renamed to it":             createOrders + `ALTER TABLE app.x RENAME TO "orders";`,
		"schema renamed":            createOrders + "ALTER SCHEMA app RENAME TO old;",
		"schema created":            createOrders + "CREATE SCHEMA app;",
		"moved":                     createOrders + `ALTER TABLE "orders" SET SCHEMA app;`,
		"recreated":                 `DROP TABLE "orders";` + createOrders,
		"renamed away, recreated":   `ALTER TABLE "orders" RENAME TO "o2";` + createOrders,
		"DO block":                  createOrders + "DO $$ BEGIN PERFORM 1; END $$;",
		"function call":             createOrders + "SELECT f();",
		"function in an index":      createOrders + "CREATE INDEX ON customers (f(id));",
		"function in a default":     createOrders + "ALTER TABLE customers ADD COLUMN n int DEFAULT f();",
		"rows inserted":             createOrders + `INSERT INTO "orders" SELECT 1, 1;`,
		"partition attached":        createOrders + `ALTER TABLE "orders" ATTACH PARTITION old DEFAULT;`,
		"rolled back":               noTx + "BEGIN;" + createOrders + "ROLLBACK;",
		"SET LOCAL ends at COMMIT":  noTx + "BEGIN; SET LOCAL search_path = app;" + createOrders + "COMMIT;",
		"unparsable statement":      createOrders + "\nNOT SQL;\n",
	} {
		p := Build(parse.ParseFile("V.sql", sql+indexOrders))
		s := p.Statements[len(p.Statements)-1]
		if s.NewTable || !slices.Contains(s.Subjects, "public.orders") || !slices.Contains(s.Requires, ATK005b) || !slices.Contains(s.Requires, WriteStall) {
			t.Errorf("%s: new %v subjects %v requires %v", name, s.NewTable, s.Subjects, s.Requires)
		}
	}
	// Statements that lock a table the plan cannot name, or name it with a schema.
	for _, sql := range []string{
		`ALTER TABLE "orders" DROP CONSTRAINT unknown_fk;`,
		`ALTER TABLE "orders" ATTACH PARTITION old DEFAULT;`,
		`ALTER TABLE "orders" ADD FOREIGN KEY ("id") REFERENCES public.orders ("id");`,
		`ALTER TABLE public.orders ADD FOREIGN KEY ("id") REFERENCES "customers" ("id");`,
		`CREATE INDEX ON public.orders ("id");`,
	} {
		p := Build(parse.ParseFile("V.sql", createOrders+sql))
		if s := p.Statements[1]; s.NewTable || !slices.Contains(s.Subjects, "public.orders") {
			t.Errorf("%s: new %v subjects %v", sql, s.NewTable, s.Subjects)
		}
	}
}

// What a name means does not carry over to another file or past the end of a
// transaction, where SET LOCAL ends.
func TestPlan_UnqualifiedNewTableSegments(t *testing.T) {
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
		{"one call", []script.Segment{seg(false, "a", createOrders+indexOrders)}, true},
		{"two calls in one transaction", []script.Segment{seg(true, "a", createOrders, indexOrders)}, true},
		{"two transactions", []script.Segment{seg(true, "a", createOrders), seg(true, "a", indexOrders)}, false},
		{"implicit transaction ended", []script.Segment{seg(false, "a", "SET LOCAL search_path = app;"+createOrders, indexOrders)}, false},
		{"two files", []script.Segment{seg(false, "a", createOrders), seg(false, "b", indexOrders)}, false},
	} {
		p := BuildScript(script.Script{Segments: tc.segs}, Options{})
		if s := p.Statements[len(p.Statements)-1]; s.NewTable != tc.want {
			t.Errorf("%s: NewTable %v, want %v", tc.name, s.NewTable, tc.want)
		}
	}
}

// A new schema may be the "$user" one: a later unqualified CREATE TABLE lands
// there, so it does not exempt public.orders, even with a confirmed path.
func TestPlan_CreateSchemaEndsNewTables(t *testing.T) {
	for schema, want := range map[string]bool{"app": false, "public": true} {
		p := BuildWith(parse.ParseFile("V.sql", "CREATE SCHEMA IF NOT EXISTS "+schema+"; CREATE TABLE orders (id int); CREATE INDEX ON public.orders (id);"), Options{PublicSearchPath: true})
		if s := p.Statements[2]; s.NewTable != want {
			t.Errorf("CREATE SCHEMA %s: NewTable %v, want %v", schema, s.NewTable, want)
		}
	}
}
