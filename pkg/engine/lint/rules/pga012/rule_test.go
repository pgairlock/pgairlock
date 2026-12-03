package pga012_test

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

const addFK = "ALTER TABLE public.orders ADD CONSTRAINT f FOREIGN KEY (customer_id) REFERENCES public.customers (id)"

func TestValidatedForeignKey(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		want      int
	}{
		{"table constraint", addFK, 1},
		{"unnamed", "ALTER TABLE public.orders ADD FOREIGN KEY (customer_id) REFERENCES public.customers (id)", 1},
		{"one finding per key", addFK + ", ADD CONSTRAINT g FOREIGN KEY (shop_id) REFERENCES public.shops (id)", 2},
		{"new column, table constraint", "ALTER TABLE public.orders ADD COLUMN c bigint, ADD FOREIGN KEY (c) REFERENCES public.customers (id)", 1},
		{"not valid", addFK + " NOT VALID", 0},
		{"not valid, then validate", addFK + " NOT VALID; ALTER TABLE public.orders VALIDATE CONSTRAINT f", 0},
		{"other constraint", "ALTER TABLE public.orders ADD CONSTRAINT k CHECK (id > 0)", 0},

		// PostgreSQL skips the scan for an added column without a default: every value is null.
		{"inline, no default", "ALTER TABLE public.orders ADD COLUMN c bigint REFERENCES public.customers (id)", 0},
		{"inline, default", "ALTER TABLE public.orders ADD COLUMN c bigint DEFAULT 1 REFERENCES public.customers (id)", 1},
		{"inline, default last", "ALTER TABLE public.orders ADD COLUMN c bigint REFERENCES public.customers (id) DEFAULT 1", 1},
		{"inline, generated", "ALTER TABLE public.orders ADD COLUMN c bigint GENERATED ALWAYS AS (id) STORED REFERENCES public.customers (id)", 1},
		{"inline, default on another column", "ALTER TABLE public.orders ADD COLUMN n int DEFAULT 1, ADD COLUMN c bigint REFERENCES public.customers (id)", 0},

		{"create table", "CREATE TABLE public.orders (id bigint, customer_id bigint REFERENCES public.customers (id))", 0},
		{"new table, existing referenced table", "CREATE TABLE public.orders (id bigint, customer_id bigint); " + addFK, 0},
		{"new partitioned table", "CREATE TABLE public.orders (id bigint, customer_id bigint) PARTITION BY RANGE (id); " + addFK, 0},
		{"existing table, new referenced table", "CREATE TABLE public.customers (id bigint PRIMARY KEY); " + addFK, 1},
		{"maybe existing table", "CREATE TABLE IF NOT EXISTS public.orders (id bigint, customer_id bigint); " + addFK, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var own []lint.Finding
			for _, f := range lint.Run(plan.Build(parse.ParseFile("test.sql", tc.sql)), lint.Rules()) {
				if f.Rule == "PGA012" {
					own = append(own, f)
				}
			}
			if len(own) != tc.want {
				t.Fatalf("got %+v; want %d PGA012 findings", own, tc.want)
			}
			for _, f := range own {
				// NOT VALID fails on a partitioned table before PostgreSQL 18, so the fix must say so.
				for _, part := range []string{"NOT VALID", "VALIDATE CONSTRAINT", "separate transaction", "partitioned", "PG 18"} {
					if !strings.Contains(f.Fix, part) {
						t.Errorf("fix lacks %q: %s", part, f.Fix)
					}
				}
				if f.Severity != lint.Error || f.Line < 1 || f.Statement < 1 {
					t.Errorf("incomplete finding: %+v", f)
				}
			}
		})
	}
}

// The scan runs under the strongest lock of the whole statement: ADD COLUMN
// raises it to ACCESS EXCLUSIVE, which blocks reads too.
func TestMessageNamesHeldLock(t *testing.T) {
	for sql, want := range map[string]string{
		addFK: "holding SHARE ROW EXCLUSIVE on public.orders",
		"ALTER TABLE public.orders ADD COLUMN c bigint DEFAULT 1 REFERENCES public.customers (id)": "holding ACCESS EXCLUSIVE on public.orders",
	} {
		found := false
		for _, f := range lint.Run(plan.Build(parse.ParseFile("test.sql", sql)), lint.Rules()) {
			found = found || f.Rule == "PGA012" && strings.Contains(f.Message, want)
		}
		if !found {
			t.Errorf("%s: no PGA012 message with %q", sql, want)
		}
	}
}

// The plan decides which tables are new, also for unqualified names (#321).
func TestUnqualifiedNewTable(t *testing.T) {
	const create = `CREATE TABLE "orders" ("id" int, "customerId" int);`
	for _, tc := range []struct {
		name, between string
		want          bool
	}{
		{"prisma", `CREATE UNIQUE INDEX "k" ON "orders"("customerId");`, false},
		{"search_path changed", "SET search_path = app;", true},
		// CASCADE may remove relations the plan cannot name, such as partitions,
		// so it ends every new-table exemption: the rule keeps reporting.
		{"other table dropped with CASCADE", "DROP TABLE old CASCADE;", true},
		{"other table dropped", "DROP TABLE old;", false},
	} {
		sql := create + tc.between + `ALTER TABLE "orders" ADD CONSTRAINT "f" FOREIGN KEY ("customerId") REFERENCES "customers"("id");`
		got := false
		for _, f := range lint.Run(plan.Build(parse.ParseFile("test.sql", sql)), lint.Rules()) {
			got = got || f.Rule == "PGA012"
		}
		if got != tc.want {
			t.Errorf("%s: flagged %v, want %v", tc.name, got, tc.want)
		}
	}
}
