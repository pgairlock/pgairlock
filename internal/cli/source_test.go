package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// flywayTestdata is the Flyway adapter's fixture directory (behaviour checked
// with Flyway 13.13.0, see its README).
const flywayTestdata = "../../pkg/engine/source/flyway/testdata"

// writeMigrations writes files (name → SQL) into a new directory.
func writeMigrations(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, sql := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(sql), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// #294: --from/--dir select a migration source; --file and positional files
// stay for single files and are exclusive with them; every misuse is a usage
// error (exit 2) before anything is read or executed.
func TestSourceFlags_Validation(t *testing.T) {
	dir := filepath.Join(flywayTestdata, "cic")
	cases := []struct {
		name string
		args []string
		msg  string
	}{
		{"lint files and --from", []string{"lint", "--json", "--from", "flyway", "--dir", dir, greenFixture}, "mutually exclusive"},
		{"plan file and --from", []string{"plan", "--json", "--from", "flyway", "--dir", dir, greenFixture}, "mutually exclusive"},
		{"rehearse --file and --from", []string{"rehearse", "--json", "--from", "flyway", "--dir", dir, "--file", greenFixture}, "mutually exclusive"},
		{"rehearse --undo and --from", []string{"rehearse", "--json", "--from", "flyway", "--dir", dir, "--undo", greenFixture}, "mutually exclusive"},
		{"lint --dir without --from", []string{"lint", "--json", "--dir", dir}, "--dir needs --from"},
		{"rehearse --dir without --from", []string{"rehearse", "--json", "--dir", dir}, "--dir needs --from"},
		{"lint --from without --dir", []string{"lint", "--json", "--from", "flyway"}, "--from needs --dir"},
		{"plan --from without --dir", []string{"plan", "--json", "--from", "flyway"}, "--from needs --dir"},
		{"rehearse --from without --dir", []string{"rehearse", "--json", "--from", "flyway"}, "--from needs --dir"},
		{"unknown tool", []string{"lint", "--json", "--from", "liquibase", "--dir", dir}, `unknown migration tool "liquibase" (supported: drizzle, flyway, prisma)`},
		{"rehearse unknown tool", []string{"rehearse", "--json", "--from", "liquibase", "--dir", dir}, "supported: drizzle, flyway, prisma"},
		{"--pending without --from", []string{"plan", "--json", "--pending", "after:1", greenFixture}, "--pending needs --from"},
		{"--tool-version without --from", []string{"rehearse", "--json", "--tool-version", "13.13.0", "--file", greenFixture}, "--tool-version needs --from"},
		{"--prisma-parse without --from prisma", []string{"lint", "--json", "--from", "flyway", "--dir", dir, "--prisma-parse", "split"}, "--prisma-parse needs --from prisma"},
		{"bad --prisma-parse", []string{"lint", "--json", "--from", "prisma", "--dir", dir, "--prisma-parse", "maybe"}, "--prisma-parse"},
		{"bad --pending", []string{"lint", "--json", "--from", "flyway", "--dir", dir, "--pending", "latest"}, "want all, after:<id> or history"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, stderr, code := runCLI(t, nil, c.args...)
			if code != envelope.ExitUsage {
				t.Fatalf("exit %d, want %d\n%s%s", code, envelope.ExitUsage, out, stderr)
			}
			env := parseEnvelope(t, out)
			if env.OK || env.Error.Code != envelope.CodeUsage || !strings.Contains(env.Error.Message, c.msg) {
				t.Fatalf("want usage error containing %q, got %s", c.msg, out)
			}
		})
	}
}

// M-AC6 at CLI level: a fact the adapter cannot establish is an invalid-input
// error naming path:line and the reason; nothing runs and no proof is written.
func TestSourceSemanticsError(t *testing.T) {
	placeholder := writeMigrations(t, map[string]string{"V1__x.sql": "-- uses an undeclared placeholder\nCREATE TABLE ${nope} (id int);\n"})
	cases := []struct {
		name, dir, version, loc, reason string
	}{
		{"unknown placeholder", placeholder, "13.13.0", "V1__x.sql:2:", "no value provided for placeholder ${nope}"},
		{"mixed script", filepath.Join(flywayTestdata, "mixed"), "13.13.0", "V1__ledger.sql:6:", "detected both transactional and non-transactional statements"},
		{"no tool version", placeholder, "", "", "the Flyway version cannot be read"},
	}
	for _, c := range cases {
		for _, cmd := range []string{"lint", "plan", "rehearse"} {
			t.Run(c.name+"/"+cmd, func(t *testing.T) {
				proofPath := filepath.Join(t.TempDir(), "proof.json")
				args := []string{cmd, "--json", "--from", "flyway", "--dir", c.dir}
				if c.version != "" {
					args = append(args, "--tool-version", c.version)
				}
				if cmd == "rehearse" {
					// Not a lab: reaching the lab would be a policy refusal (exit 4), not exit 2.
					args = append(args, "--out", proofPath, "--lab-dsn", "postgres://x@198.51.100.7:5432/postgres")
				}
				out, stderr, code := runCLI(t, nil, args...)
				if code != envelope.ExitUsage {
					t.Fatalf("exit %d, want %d\n%s%s", code, envelope.ExitUsage, out, stderr)
				}
				env := parseEnvelope(t, out)
				if env.OK || env.Error.Code != envelope.CodeInvalidInput {
					t.Fatalf("want invalid_input, got %s", out)
				}
				wantLoc := filepath.ToSlash(c.dir) + "/" + c.loc
				if c.loc == "" {
					wantLoc = filepath.ToSlash(c.dir) + ": "
				}
				if !strings.Contains(env.Error.Message, wantLoc) || !strings.Contains(env.Error.Message, c.reason) {
					t.Fatalf("message %q, want %q and %q", env.Error.Message, wantLoc, c.reason)
				}
				if _, err := os.Stat(proofPath); !os.IsNotExist(err) {
					t.Fatalf("a proof was written: %v", err)
				}
			})
		}
	}
}

type lintEnvelope struct {
	OK   bool `json:"ok"`
	Data struct {
		Files    int `json:"files"`
		Findings []struct {
			Rule      string `json:"rule"`
			File      string `json:"file"`
			Line      int    `json:"line"`
			Statement int    `json:"statement"`
			Migration string `json:"migration"`
		} `json:"findings"`
	} `json:"data"`
}

func lintSource(t *testing.T, wantCode int, args ...string) lintEnvelope {
	t.Helper()
	out, stderr, code := runCLI(t, nil, append([]string{"lint", "--json"}, args...)...)
	if code != wantCode {
		t.Fatalf("exit %d, want %d\n%s%s", code, wantCode, out, stderr)
	}
	parseEnvelope(t, out)
	var env lintEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	return env
}

// Lint findings of a migration source name the file it was written in
// (relative to the working directory, like --dir), the line in that file and
// the migration id.
func TestLintFromFlyway_Origins(t *testing.T) {
	dir := writeMigrations(t, map[string]string{
		"V1__ledger.sql":   "CREATE TABLE ledger (id int, account int);\n",
		"V2__customer.sql": "-- the index blocks writes on customers\n\nCREATE INDEX customers_x_idx ON public.customers (id);\n",
	})
	env := lintSource(t, envelope.ExitFindings, "--from", "flyway", "--dir", dir, "--tool-version", "13.13.0")
	if env.Data.Files != 2 {
		t.Errorf("files %d, want 2 (pending migrations)", env.Data.Files)
	}
	found := false
	for _, f := range env.Data.Findings {
		if f.Rule == "PGA001" {
			found = true
			if f.File != filepath.ToSlash(filepath.Join(dir, "V2__customer.sql")) || f.Line != 3 || f.Migration != "2" || f.Statement != 2 {
				t.Errorf("PGA001 at %s:%d statement %d migration %q, want V2__customer.sql:3 statement 2 migration 2", f.File, f.Line, f.Statement, f.Migration)
			}
		}
	}
	if !found {
		t.Fatalf("no PGA001 finding: %+v", env.Data.Findings)
	}
	// A single file keeps its output: no migration field.
	out, _, _ := runCLI(t, nil, "lint", "--json", redFixture)
	if strings.Contains(out, `"migration"`) {
		t.Errorf("single-file lint output gained a migration field:\n%s", out)
	}
}

// fakeAdapter returns a fixed script (tests of adapter-independent CLI behaviour).
type fakeAdapter struct{ res source.Result }

func (fakeAdapter) Tool() string                                 { return "faketool" }
func (a fakeAdapter) Load(source.Options) (source.Result, error) { return a.res, nil }

func registerFake(t *testing.T, a source.Adapter) {
	t.Helper()
	prev, had := sourceAdapters[a.Tool()]
	sourceAdapters[a.Tool()] = a
	t.Cleanup(func() {
		if had {
			sourceAdapters[a.Tool()] = prev
		} else {
			delete(sourceAdapters, a.Tool())
		}
	})
}

// Statements the tool itself sends (issuer tool) are planned and rehearsed
// but never linted: the user cannot change them.
func TestLintFromSource_ExcludesToolStatements(t *testing.T) {
	const idx = "CREATE INDEX customers_x_idx ON public.customers (id);"
	tool := script.Parse(script.IssuerTool, "", "", 1, idx)
	mig := script.Parse(script.IssuerMigration, "V1__a.sql", "1", 4, idx)
	registerFake(t, fakeAdapter{res: source.Result{
		Script: script.Script{Segments: []script.Segment{{Tx: true, Batches: []script.Batch{tool, mig}}}},
		Source: source.Source{Tool: "faketool", ToolVersion: "1", VersionSource: "flag", Pending: []string{"1"}},
	}})
	env := lintSource(t, envelope.ExitFindings, "--from", "faketool", "--dir", "proj")
	if len(env.Data.Findings) == 0 {
		t.Fatal("the migration's statement has no finding")
	}
	for _, f := range env.Data.Findings {
		if f.Statement != 2 || f.File != "proj/V1__a.sql" || f.Line != 4 {
			t.Errorf("finding %+v: only statement 2 (proj/V1__a.sql:4) may have findings; statement 1 is tool-issued", f)
		}
	}
}

// plan --from prints the script: segments, batches and each statement's origin.
func TestPlanFromFlyway_Human(t *testing.T) {
	out, stderr, code := runCLI(t, nil, "plan", "--from", "flyway", "--dir", filepath.Join(flywayTestdata, "cic"), "--tool-version", "13.13.0")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{
		"flyway 13.13.0",
		"segment 1 (transaction)",
		"segment 2 (no transaction)",
		"V1__create_ledger.sql:1 (migration 1)",
		"V2__index_ledger.sql:2 (migration 2)",
		"create_index_concurrently",
		"flyway.postgresql.transactional.lock",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("plan output lacks %q:\n%s", want, out)
		}
	}
}

// plan --json is schema plan.v1, which describes one file and allows no
// script shape: a migration source with --json is refused, not squeezed into
// a lossy v1 shape.
func TestPlanFromFlyway_JSONRefused(t *testing.T) {
	out, _, code := runCLI(t, nil, "plan", "--json", "--from", "flyway", "--dir", filepath.Join(flywayTestdata, "cic"), "--tool-version", "13.13.0")
	env := parseEnvelope(t, out)
	if code != envelope.ExitUsage || env.OK || env.Error.Code != envelope.CodeUsage || !strings.Contains(env.Error.Message, "plan.v1") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// Prisma and Drizzle are registered: lint reads their layouts (the adapters'
// own testdata) and reports findings at the origin.
func TestLintFromPrismaAndDrizzle(t *testing.T) {
	for _, c := range []struct{ tool, dir, version string }{
		{"prisma", filepath.Join("..", "..", "pkg", "engine", "source", "prisma", "testdata", "cic_mixed"), "7.10.1"},
		{"drizzle", filepath.Join("..", "..", "pkg", "engine", "source", "drizzle", "testdata", "cic", "drizzle"), "0.45.4"},
	} {
		t.Run(c.tool, func(t *testing.T) {
			out, stderr, code := runCLI(t, nil, "lint", "--json", "--from", c.tool, "--dir", c.dir, "--tool-version", c.version)
			if code != envelope.ExitOK && code != envelope.ExitFindings {
				t.Fatalf("exit %d\n%s%s", code, out, stderr)
			}
			if env := parseEnvelope(t, out); !env.OK {
				t.Fatalf("not ok: %s", out)
			}
		})
	}
}

// Review of #302: suggested follow-up commands keep the parser declaration.
func TestSourceArgsKeepPrismaParse(t *testing.T) {
	s := sourceFlags{from: "prisma", dir: "prisma/migrations", toolVersion: "7.10.1", pending: "all", prismaParse: "split"}
	if got := s.args(); !strings.Contains(got, "--prisma-parse split") {
		t.Fatalf("args() = %q, want --prisma-parse split", got)
	}
}
