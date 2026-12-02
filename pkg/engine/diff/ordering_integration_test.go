//go:build integration

package diff

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestInlineForeignKeysApply(t *testing.T) {
	for _, tc := range []struct{ name, old, target string }{
		{"set_not_null", "CREATE TABLE public.t(a int);", "CREATE TABLE public.t(a int NOT NULL);"},
		{"drop_not_null", "CREATE TABLE public.t(a int NOT NULL);", "CREATE TABLE public.t(a int);"},
		{"type_and_not_null", `CREATE TABLE public."T"("A" int);`, `CREATE TABLE public."T"("A" bigint NOT NULL);`},
		{"added_column_index", `CREATE TABLE public.parent(id int PRIMARY KEY); CREATE TABLE public.child(id int);`, `CREATE TABLE public.parent(id int PRIMARY KEY); CREATE TABLE public.child(id int, pid int REFERENCES public.parent(id)); CREATE INDEX child_pid ON public.child(pid);`},
		{"added_column_check", `CREATE TABLE public.parent(id int PRIMARY KEY); CREATE TABLE public.child(id int);`, `CREATE TABLE public.parent(id int PRIMARY KEY); CREATE TABLE public.child(id int, pid int REFERENCES public.parent(id), CONSTRAINT positive CHECK(pid > 0));`},
		{"added_column_unique", `CREATE TABLE public.parent(id int PRIMARY KEY); CREATE TABLE public.child(id int);`, `CREATE TABLE public.parent(id int PRIMARY KEY); CREATE TABLE public.child(id int, pid int REFERENCES public.parent(id), CONSTRAINT unique_pid UNIQUE(pid));`},
		{"new_table_late_primary_key", ``, `CREATE TABLE public.parent(id int); ALTER TABLE public.parent ADD CONSTRAINT parent_pkey PRIMARY KEY(id); CREATE TABLE public.child(pid int REFERENCES public.parent(id));`},
		{"named_fk_options", ``, `CREATE TABLE public.parent(id int); CREATE UNIQUE INDEX parent_id ON public.parent(id); CREATE TABLE public.child(pid int CONSTRAINT child_fk REFERENCES public.parent(id) ON UPDATE CASCADE ON DELETE SET NULL DEFERRABLE INITIALLY DEFERRED);`},
		{"table_fk_cycle", ``, `CREATE TABLE public.a(id int PRIMARY KEY, bid int); CREATE TABLE public.b(id int PRIMARY KEY, aid int, CONSTRAINT b_fk FOREIGN KEY(aid) REFERENCES public.a(id)); ALTER TABLE public.a ADD CONSTRAINT a_fk FOREIGN KEY(bid) REFERENCES public.b(id);`},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			ctx := context.Background()
			admin, err := pgx.ConnectConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close(ctx)
			var version int
			if err := admin.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
				t.Fatal(err)
			}
			if major := version / 10000; major < 14 || major > 18 {
				t.Fatalf("need a supported PostgreSQL (14 to 18), got %d", version)
			}
			db := func(suffix string) *pgx.Conn {
				name := fmt.Sprintf("diff_order_%d_%s", time.Now().UnixNano(), suffix)
				quoted := pgx.Identifier{name}.Sanitize()
				if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					cleanup, err := pgx.ConnectConfig(ctx, cfg)
					if err != nil {
						t.Error(err)
						return
					}
					defer cleanup.Close(ctx)
					if _, err := cleanup.Exec(ctx, "DROP DATABASE "+quoted); err != nil {
						t.Error(err)
					}
				})
				cc := cfg.Copy()
				cc.Database = name
				conn, err := pgx.ConnectConfig(ctx, cc)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { conn.Close(ctx) })
				return conn
			}
			actual, target := db("actual"), db("target")
			if tc.old != "" {
				if _, err := actual.Exec(ctx, tc.old); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := target.Exec(ctx, tc.target); err != nil {
				t.Fatal(err)
			}
			if tc.name == "set_not_null" || tc.name == "drop_not_null" {
				if _, err := actual.Exec(ctx, "INSERT INTO public.t VALUES (1)"); err != nil {
					t.Fatal(err)
				}
			}
			r := run(tc.old, tc.target)
			if len(r.Unknown) != 0 {
				t.Fatalf("unknown: %+v", r.Unknown)
			}
			for _, s := range r.Statements {
				if _, err := actual.Exec(ctx, s.SQL); err != nil {
					t.Fatalf("derived SQL %s: %v", s.SQL, err)
				}
			}
			// Compare the target dump's realized catalog, including column order,
			// defaults, constraints (names and FK options), and indexes.
			snapshot := func(conn *pgx.Conn) string {
				var result string
				err := conn.QueryRow(ctx, `SELECT coalesce(jsonb_agg(x ORDER BY x::text)::text, '[]') FROM (
SELECT jsonb_build_array('column', c.relname, a.attname, a.attnum, format_type(a.atttypid,a.atttypmod), a.attnotnull, pg_get_expr(d.adbin,d.adrelid)) x
FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid LEFT JOIN pg_attrdef d ON d.adrelid=c.oid AND d.adnum=a.attnum WHERE n.nspname='public' AND c.relkind='r' AND a.attnum>0 AND NOT a.attisdropped
UNION ALL SELECT jsonb_build_array('constraint', c.relname, k.conname, pg_get_constraintdef(k.oid)) FROM pg_constraint k JOIN pg_class c ON c.oid=k.conrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public'
UNION ALL SELECT jsonb_build_array('index', tablename, indexname, indexdef) FROM pg_indexes WHERE schemaname='public'
) s`).Scan(&result)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			if got, want := snapshot(actual), snapshot(target); got != want {
				t.Fatalf("catalog mismatch\ngot %s\nwant %s", got, want)
			}
		})
	}
}
