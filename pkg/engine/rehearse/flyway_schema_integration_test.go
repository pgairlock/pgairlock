//go:build integration

package rehearse_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/flyway"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// #292: a Flyway default schema other than public is the migration session's
// schema: ledger exists only in app, and t_new is created there, never in
// public. A schema missing from the template is refused.
func TestRehearseScript_FlywayDefaultSchema(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"flyway.conf": "flyway.defaultSchema=app\n",
		"V1__a.sql":   "ALTER TABLE ledger ADD COLUMN note text;\nCREATE TABLE t_new (id int);\nSET search_path = pg_catalog;\n",
		"V2__b.sql":   "ALTER TABLE app.t_new ADD COLUMN x int;\nALTER TABLE t_new ADD COLUMN y int;\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := flyway.Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil {
		t.Fatal(err)
	}
	o := scriptOptions(t, &r)
	missing := o.Template
	o.Template = labtest.ScratchTemplate(t, o.Admin, golden.TestTemplate, "CREATE SCHEMA empty; CREATE SCHEMA app; CREATE TABLE app.ledger (id bigint PRIMARY KEY); INSERT INTO app.ledger SELECT generate_series(0, 99);")
	p := rehearseScript(t, o)
	// Unqualified names are measured in app but not resolved by the plan: never green.
	if len(p.Trials) == 0 || p.Verdict == proof.VerdictGreen {
		t.Errorf("verdict %s, %d trials", p.Verdict, len(p.Trials))
	}
	for _, tr := range p.Trials {
		if !tr.MigrationCompleted {
			t.Errorf("the migration did not run as Flyway runs it: %+v", tr)
		}
	}
	measured := false
	for _, ob := range p.Observations {
		if ob.Type == "probe_lock_wait_ms" {
			measured = measured || strings.Contains(ob.Subject, "app.ledger")
			if strings.Contains(ob.Subject, "public.") {
				t.Errorf("probed %s, want only tables of app", ob.Subject)
			}
		}
	}
	if !measured {
		t.Error("app.ledger was not probed")
	}

	// --pending history looks for the table, and for other objects, in that schema only:
	// public has tables in this template, the schema "empty" has none.
	for schema, nonEmpty := range map[string]bool{"app": true, "empty": false} {
		h, err := rehearse.ReadHistory(context.Background(), o.Admin, o.Template, source.HistoryTable{Tool: "flyway", Schema: schema, Table: "flyway_schema_history"}, nil)
		if err != nil || !h.Missing || h.NonEmptySchema != nonEmpty {
			t.Errorf("history in %s: %+v, %v; want missing, non-empty %v", schema, h, err, nonEmpty)
		}
	}

	o.Template = missing
	if _, err := rehearse.Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), `default schema "app" does not exist`) {
		t.Errorf("a template without the default schema: %v, want a refusal", err)
	}
}

// #292: an attack that repeats one statement on another session (ATK-003
// repairs an interrupted CREATE INDEX CONCURRENTLY) runs it under the
// same session setup, or a correct migration looks unrepairable.
func TestRehearseScript_FlywayDefaultSchemaRepair(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"flyway.conf": "flyway.defaultSchema=app\nflyway.postgresql.transactional.lock=false\n",
		"V1__i.sql":   "CREATE INDEX CONCURRENTLY ledger_id2 ON ledger (id);\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := flyway.Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil {
		t.Fatal(err)
	}
	o := scriptOptions(t, &r)
	o.Template = labtest.ScratchTemplate(t, o.Admin, golden.TestTemplate, "CREATE SCHEMA app; CREATE TABLE app.ledger (id bigint PRIMARY KEY); INSERT INTO app.ledger SELECT generate_series(0, 1000000);")
	for _, a := range rehearseScript(t, o).Attacks {
		if a.ID == "ATK-003" {
			if a.Status != proof.AttackHeld {
				t.Errorf("ATK-003 %s: %s", a.Status, a.Report)
			}
			return
		}
	}
	t.Error("ATK-003 did not run on app.ledger")
}
