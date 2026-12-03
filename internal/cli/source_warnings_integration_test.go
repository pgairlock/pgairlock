//go:build integration

package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

// M-AC7 end to end: Drizzle will skip "late", so it is not rehearsed, the JSON
// proof and its Markdown carry the warning, and the verdict does not depend on it.
func TestCLIRehearseDrizzle_SkippedMigrationWarning(t *testing.T) {
	env, cfg := sourceLab(t)
	admin, err := pgx.Connect(context.Background(), env[EnvLabDSN])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })
	env[EnvTemplate] = labtest.ScratchTemplate(t, admin, golden.TestTemplate, `CREATE SCHEMA drizzle;
CREATE TABLE drizzle.__drizzle_migrations (id SERIAL PRIMARY KEY, hash text NOT NULL, created_at bigint);
INSERT INTO drizzle.__drizzle_migrations (hash, created_at) VALUES ('x', 200);`)

	root := t.TempDir()
	dir := filepath.Join(root, "drizzle")
	if err := os.MkdirAll(filepath.Join(dir, "meta"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		".git":         "", // stops the upward search
		"package.json": `{"dependencies":{"pg":"8.0.0"}}`,
		"drizzle/meta/_journal.json": `{"version":"7","dialect":"postgresql","entries":[
{"tag":"done","when":200},{"tag":"late","when":100},{"tag":"next","when":300}]}`,
		"drizzle/done.sql": "SELECT 1;", "drizzle/late.sql": "SELECT 1/0;",
		"drizzle/next.sql": "CREATE TABLE drizzle_next (id bigint PRIMARY KEY);",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Amber with or without the warning: a lone CREATE TABLE has no required invariant.
	_, p := rehearseSource(t, env, cfg, dir, envelope.ExitAmber, "--from", "drizzle", "--tool-version", "0.45.4", "--pending", "history")
	if got := p.Change.Source.Pending; !reflect.DeepEqual(got, []string{"next"}) {
		t.Errorf("rehearsed %v, want only [next]", got)
	}
	const want = "Drizzle will skip late"
	found := false
	for _, w := range p.Warnings {
		found = found || strings.HasPrefix(w.What, want)
	}
	if !found || !strings.Contains(render.Markdown(p), want) {
		t.Errorf("warnings %+v: want %q in the proof and its Markdown", p.Warnings, want)
	}
	without := p
	without.Warnings = nil
	if v := proof.ComputeVerdict(without); v != p.Verdict {
		t.Errorf("verdict %s, without warnings %s", p.Verdict, v)
	}
}
