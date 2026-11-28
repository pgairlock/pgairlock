//go:build integration

package atk004

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
)

func TestMain(m *testing.M) { labtest.Main(m) }

// Every kind of the published model is seen by the snapshot, and a change of
// state (NOT VALID → validated) shows as "changed".
func TestSnapshotCoversTheSupportedModel(t *testing.T) {
	dsn := os.Getenv("PGAIRLOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("PGAIRLOCK_TEST_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	const db = "pgairlock_clone_it_catalog"
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+db+" TEMPLATE "+golden.TestTemplate); err != nil {
		t.Fatal(err)
	}
	cfg := admin.Config().Copy()
	cfg.Database = db
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close(ctx)
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db)
	})
	before, err := TakeSnapshot(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"schema:public", "table:public.customers", "column:public.customers.name",
		"constraint:public.customers.customers_pkey", "index:public.customers_pkey", "sequence:public.customer_interactions_id_seq"} {
		if _, ok := before[k]; !ok {
			t.Errorf("snapshot misses %s", k)
		}
	}
	ddl := `CREATE TYPE mood AS ENUM ('ok', 'bad');
CREATE SCHEMA audit;
CREATE SEQUENCE audit.s;
CREATE VIEW audit.v AS SELECT id FROM public.customers;
CREATE FUNCTION audit.f() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$;
CREATE TRIGGER t BEFORE UPDATE ON public.customers FOR EACH ROW EXECUTE FUNCTION audit.f();
ALTER TABLE public.customers ENABLE ROW LEVEL SECURITY;
CREATE POLICY p ON public.customers USING (true);
ALTER TABLE public.customers ADD CONSTRAINT name_set CHECK (name IS NOT NULL) NOT VALID;`
	if _, err := c.PgConn().Exec(ctx, ddl).ReadAll(); err != nil {
		t.Fatal(err)
	}
	after, err := TakeSnapshot(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ch := range Diff(after, before) {
		got = append(got, ch.Kind+" "+ch.Object)
	}
	want := []string{
		"extra constraint:public.customers.name_set",
		"extra enum:public.mood",
		"extra policy:public.customers.p",
		"extra schema:audit",
		"extra sequence:audit.s",
		"changed table:public.customers",
		"extra trigger:public.customers.t",
		"extra view:audit.v",
	}
	for _, w := range want {
		if !strings.Contains(strings.Join(got, "\n"), w) {
			t.Errorf("diff misses %q; got:\n%s", w, strings.Join(got, "\n"))
		}
	}
	if _, err := c.Exec(ctx, "ALTER TABLE public.customers VALIDATE CONSTRAINT name_set"); err != nil {
		t.Fatal(err)
	}
	validated, err := TakeSnapshot(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	d := Diff(validated, after)
	if len(d) != 1 || d[0].Kind != "changed" || d[0].Object != "constraint:public.customers.name_set" ||
		!strings.Contains(d[0].WorkDef, "validated=true") || !strings.Contains(d[0].RefDef, "validated=false") {
		t.Fatalf("VALIDATE CONSTRAINT diff = %+v", d)
	}
}
