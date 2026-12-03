//go:build integration

package cli

import (
	"context"
	"hash/crc32"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
)

// M-AC8 end to end: a lab template already holds V1 and its
// flyway_schema_history row; `--pending history` reads that table from a
// disposable clone, so lint, plan and rehearse see only V2. The clone is
// dropped and the template keeps datallowconn = false.
func TestCLIPendingHistory_OnlyNewerMigrations(t *testing.T) {
	env, cfg := sourceLab(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, env[EnvLabDSN])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })

	const v1 = "CREATE TABLE hist_ledger (id bigint PRIMARY KEY, note text);\n"
	const v2 = "CREATE INDEX hist_ledger_note_idx ON hist_ledger (note);\n"
	dir := t.TempDir()
	for name, sql := range map[string]string{"V1__ledger.sql": v1, "V2__note_idx.sql": v2} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Flyway's checksum of a one-line file: CRC32 of the line without its terminator.
	sum := int32(crc32.ChecksumIEEE([]byte(strings.TrimSuffix(v1, "\n"))))
	tpl := labtest.ScratchTemplate(t, admin, golden.TestTemplate, v1+`
INSERT INTO hist_ledger VALUES (0, 'sentinel');
CREATE TABLE flyway_schema_history (
  installed_rank int PRIMARY KEY, version varchar(50), description varchar(200) NOT NULL,
  type varchar(20) NOT NULL, script varchar(1000) NOT NULL, checksum int,
  installed_by varchar(100) NOT NULL, installed_on timestamp NOT NULL DEFAULT now(),
  execution_time int NOT NULL, success boolean NOT NULL);
INSERT INTO flyway_schema_history VALUES (1, '1', 'ledger', 'SQL', 'V1__ledger.sql', `+strconv.Itoa(int(sum))+`, 'postgres', now(), 5, true);`)
	env[EnvTemplate] = tpl
	source := []string{"--from", "flyway", "--dir", dir, "--tool-version", "13.13.0", "--pending", "history"}

	out, stderr, code := runCLI(t, env, append([]string{"plan"}, source...)...)
	if code != 0 || !strings.Contains(out, "pending: 2\n") || strings.Contains(out, "V1__ledger.sql:") {
		t.Fatalf("plan: exit %d\n%s%s", code, out, stderr)
	}
	out, stderr, code = runCLI(t, env, append([]string{"lint", "--json"}, source...)...)
	if code == envelope.ExitUsage || !parseEnvelope(t, out).OK || strings.Contains(out, "V1__ledger.sql") {
		t.Fatalf("lint: exit %d\n%s%s", code, out, stderr)
	}

	// V1 is in the template: rehearsing it again would fail on CREATE TABLE.
	// Red: ATK-006 holds a vacuum's lock, and a plain CREATE INDEX without a lock_timeout queues writes behind it.
	_, p := rehearseSource(t, env, cfg, dir, envelope.ExitFindings, "--pending", "history")
	if got := p.Change.Source.Pending; !reflect.DeepEqual(got, []string{"2"}) {
		t.Errorf("rehearsed %v, want only [2]", got)
	}
	if c := p.Change.Source.Config; c["pending"] != "history" || c["history.table"] != "public.flyway_schema_history" {
		t.Errorf("source config %v", c)
	}
	for _, tr := range p.Trials {
		if !tr.MigrationCompleted {
			t.Errorf("trial did not complete: %+v", tr)
		}
	}

	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database WHERE left(datname, length($1)) = $1`, rehearse.HistoryClonePrefix)
	if err != nil {
		t.Fatal(err)
	}
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(left) > 0 {
		t.Errorf("history clones left behind: %v %v", left, err)
	}
	var allow bool
	if err := admin.QueryRow(ctx, `SELECT datallowconn FROM pg_database WHERE datname = $1`, tpl).Scan(&allow); err != nil || allow {
		t.Errorf("template %s datallowconn = %v (%v), want false", tpl, allow, err)
	}
}
