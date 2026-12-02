//go:build integration

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// sourceLab prepares the test template and roles on the lab and returns the
// environment and the lab config path the CLI runs with.
func sourceLab(t *testing.T) (map[string]string, string) {
	t.Helper()
	dsn := labtest.DSN(t)
	pc, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if h := pc.Host; h != "127.0.0.1" && h != "localhost" && h != "::1" {
		t.Fatalf("%s must point at a loopback lab, got host %q", labtest.EnvDSN, h)
	}
	t.Setenv(golden.LabPortEnv, fmt.Sprint(pc.Port))
	ctx := context.Background()
	admin, err := pgx.ConnectConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	_, cfg := labtest.Roles(t, admin)
	return map[string]string{EnvLabDSN: dsn, EnvTemplate: golden.TestTemplate}, cfg
}

// rehearseSource runs `pgairlock rehearse --from flyway … --json --out` through
// the CLI entry, checks the exit code and returns the envelope data and the
// written proof, which must be a schema-valid v2 proof.
func rehearseSource(t *testing.T, env map[string]string, cfg, dir string, wantCode int, extra ...string) (map[string]any, proof.Proof) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "proof.json")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), append([]string{"rehearse", "--from", "flyway", "--dir", dir, "--tool-version", "13.13.0", "--json",
		"--out", out, "--lab-config", cfg, "--hold-ms", "1500"}, extra...),
		Deps{Stdout: &stdout, Stderr: &stderr, OSUser: "op", Getenv: func(k string) string { return env[k] }})
	if code != wantCode {
		t.Fatalf("exit %d, want %d\n%s\n%s", code, wantCode, stdout.String(), stderr.String())
	}
	if err := schema.Validate("envelope.v1.json", stdout.Bytes()); err != nil {
		t.Fatalf("envelope: %v\n%s", err, stdout.String())
	}
	var e struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &e); err != nil || !e.OK {
		t.Fatalf("envelope %v: %s", err, stdout.String())
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate("proof.v2.json", b); err != nil {
		t.Fatalf("proof does not validate against schema/proof.v2.json: %v\n%s", err, b)
	}
	var p proof.Proof
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.Schema != proof.SchemaProofV2 || p.Change.Source == nil || p.Change.ScriptSHA == "" {
		t.Fatalf("not a v2 script proof: schema %s source %v", p.Schema, p.Change.Source)
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict || string(got) != e.Data["verdict"] {
		t.Fatalf("stored verdict %s, computed %s, envelope %v", p.Verdict, got, e.Data["verdict"])
	}
	return e.Data, p
}

// #294: with Flyway's default postgresql.transactional.lock, CREATE INDEX
// CONCURRENTLY in a non-transactional migration never finishes under Flyway:
// the CLI writes a red v2 proof whose reasons name the fix.
func TestCLIRehearseFromFlyway_LockHangIsRed(t *testing.T) {
	env, cfg := sourceLab(t)
	data, p := rehearseSource(t, env, cfg, filepath.Join(flywayTestdata, "cic"), envelope.ExitFindings)
	reasons := fmt.Sprint(data["reasons"])
	if p.Verdict != proof.VerdictRed || !strings.Contains(reasons, "set flyway.postgresql.transactional.lock=false") {
		t.Fatalf("verdict %s, reasons %s", p.Verdict, reasons)
	}
}

// #294: REINDEX CONCURRENTLY made non-transactional by its script config, with
// Flyway's lock transaction disabled: the script runs to completion and the
// proof names each statement's origin (amber: REINDEX is not modelled).
func TestCLIRehearseFromFlyway_CompletesWithOrigins(t *testing.T) {
	env, cfg := sourceLab(t)
	dir := t.TempDir()
	src := filepath.Join(flywayTestdata, "reindex_conf")
	for _, f := range []string{"V1__create_ledger.sql", "V2__reindex.sql", "V2__reindex.sql.conf"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "flyway.conf"), []byte("flyway.postgresql.transactional.lock=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, p := rehearseSource(t, env, cfg, dir, envelope.ExitAmber)

	if p.Verdict == proof.VerdictRed {
		t.Fatalf("verdict red: %v", p.Verdict)
	}
	for _, tr := range p.Trials {
		if !tr.MigrationCompleted {
			t.Fatalf("trial did not complete: %+v", tr)
		}
	}
	var origins []string
	for _, sg := range p.Change.Segments {
		for _, b := range sg.Batches {
			for _, s := range b.Statements {
				origins = append(origins, fmt.Sprintf("%s:%d@%s", s.Origin.Path, s.Origin.Line, s.Origin.Migration))
			}
		}
	}
	if got := strings.Join(origins, " "); got != "V1__create_ledger.sql:1@1 V1__create_ledger.sql:2@1 V2__reindex.sql:1@2" {
		t.Fatalf("origins %s", got)
	}
	// REINDEX is not modelled by the plan (amber): its observation names the
	// file it was written in, not the tool (M-AC5).
	named := false
	for _, o := range p.Observations {
		named = named || (o.Type == "plan_unknown_statement" && o.Subject == "V2__reindex.sql")
	}
	if !named {
		t.Fatalf("no observation names V2__reindex.sql: %+v", p.Observations)
	}
}
