package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

const (
	ignoreIndex = `-- pgairlock:ignore PGA001 reason="small table"` + "\n"
	plainIndex  = "CREATE INDEX customers_x_idx ON public.customers (id);\n"
)

// toolProject writes a project of the tool whose migrations hold the given SQL
// and returns the lint arguments that read it.
func toolProject(t *testing.T, tool string, sqls ...string) []string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{}
	version := "13.13.0"
	var entries []string
	for i, sql := range sqls {
		n := string(rune('1' + i))
		switch tool {
		case "flyway":
			files["V"+n+"__m.sql"] = sql
		case "prisma":
			version = "7.10.1"
			files["2026120"+n+"000000_m/migration.sql"] = sql
			files["migration_lock.toml"] = "provider = \"postgresql\"\n"
		case "drizzle":
			version = "0.45.4"
			files["000"+n+"_m.sql"] = sql
			entries = append(entries, `{"idx":`+n+`,"version":"7","when":`+n+`,"tag":"000`+n+`_m","breakpoints":true}`)
			files["meta/_journal.json"] = `{"version":"7","dialect":"postgresql","entries":[` + strings.Join(entries, ",") + `]}`
			files["package.json"] = `{"dependencies":{"pg":"8.23.1"}}`
		}
	}
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"--from", tool, "--dir", dir, "--tool-version", version}
}

func lintTool(t *testing.T, args []string) []lintFinding {
	t.Helper()
	out, stderr, code := runCLI(t, nil, append([]string{"lint", "--json"}, args...)...)
	var env struct {
		OK   bool     `json:"ok"`
		Data lintData `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || !env.OK {
		t.Fatalf("exit %d, %v\n%s%s", code, err, out, stderr)
	}
	return env.Data.Findings
}

func byRule(fs []lintFinding, rule string) []lintFinding {
	var out []lintFinding
	for _, f := range fs {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

// #299: an ignore directive in a migration suppresses the next statement of
// its own file, whatever tool runs it. The same line of another migration
// keeps its finding.
func TestLintFromSource_Ignore(t *testing.T) {
	for _, tool := range sourceTools() {
		t.Run(tool, func(t *testing.T) {
			fs := byRule(lintTool(t, toolProject(t, tool, ignoreIndex+plainIndex, "\n"+plainIndex)), "PGA001")
			if len(fs) != 2 || fs[0].Status != lint.StatusIgnored || fs[0].Reason != "small table" || fs[1].Ignored() {
				t.Fatalf("want the first index ignored and the second active, got %+v", fs)
			}
		})
	}
}

// A directive at the end of a file has no statement to suppress: it must not
// reach into the next migration, and it is reported where it was written.
func TestLintFromSource_IgnoreStaysInItsFile(t *testing.T) {
	for _, tool := range sourceTools() {
		t.Run(tool, func(t *testing.T) {
			args := toolProject(t, tool, "SELECT 1;\n"+ignoreIndex, "\n\n\n"+plainIndex)
			fs := lintTool(t, args)
			if x := byRule(fs, "PGA001"); len(x) != 1 || x[0].Ignored() {
				t.Errorf("want one active PGA001, got %+v", x)
			}
			x := byRule(fs, lint.IgnoreCode)
			if len(x) != 1 || x[0].Line != 2 || x[0].Migration == "" || !strings.HasPrefix(x[0].File, filepath.ToSlash(args[3])+"/") {
				t.Errorf("want one unused directive at line 2 of the first migration, got %+v", x)
			}
		})
	}
}

// Drizzle splits a file on its breakpoint marker; a directive keeps its line
// and applies across the marker.
func TestLintFromDrizzle_IgnoreAcrossBreakpoint(t *testing.T) {
	sql := "SELECT 1;\n--> statement-breakpoint\n" + ignoreIndex + "--> statement-breakpoint\n" + plainIndex
	fs := lintTool(t, toolProject(t, "drizzle", sql))
	if x := byRule(fs, "PGA001"); len(x) != 1 || !x[0].Ignored() || len(byRule(fs, lint.IgnoreCode)) != 0 {
		t.Fatalf("want the index ignored, got %+v", fs)
	}
}

// A grouped Flyway run is one segment: the directives of every file count.
func TestLintFromFlyway_IgnoreInGroup(t *testing.T) {
	args := toolProject(t, "flyway", plainIndex, ignoreIndex+plainIndex)
	if err := os.WriteFile(filepath.Join(args[3], "flyway.conf"), []byte("flyway.group=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if x := byRule(lintTool(t, args), "PGA001"); len(x) != 2 || x[0].Ignored() || !x[1].Ignored() {
		t.Fatalf("want only the second index ignored, got %+v", x)
	}
}

// A statement the tool sends for a migration may carry that file's path; a
// directive still applies to the statement the user wrote.
func TestLintFromSource_IgnoreSkipsToolStatements(t *testing.T) {
	tool := script.Parse(script.IssuerTool, "V1__a.sql", "1", 2, "SELECT 1;")
	mig := script.Parse(script.IssuerMigration, "V1__a.sql", "1", 2, plainIndex)
	seg := script.Segment{Tx: true, Batches: []script.Batch{tool, mig},
		Comments: []script.Comment{{Text: strings.TrimSpace(ignoreIndex), Origin: script.Origin{Path: "V1__a.sql", Line: 1, Migration: "1"}}}}
	registerFake(t, fakeAdapter{res: source.Result{Script: script.Script{Segments: []script.Segment{seg}}, Source: source.Source{Tool: "faketool"}}})
	if x := byRule(lintTool(t, []string{"--from", "faketool", "--dir", "proj"}), "PGA001"); len(x) != 1 || !x[0].Ignored() {
		t.Fatalf("want the migration's index ignored, got %+v", x)
	}
}

// #299: the PGA001 fix says how the tool itself runs CREATE INDEX
// CONCURRENTLY; the pgairlock header means nothing to it.
func TestLintFromSource_PGA001Fix(t *testing.T) {
	unique := "ALTER TABLE public.customers ADD CONSTRAINT customers_x_key UNIQUE (id);\n"
	for tool, want := range map[string][]string{
		"flyway":  {"alone in its own script", "executeInTransaction=false in <script>.sql.conf", "flyway.postgresql.transactional.lock=false"},
		"prisma":  {"alone in its own migration.sql"},
		"drizzle": {"outside Drizzle's migrator"},
	} {
		t.Run(tool, func(t *testing.T) {
			fs := byRule(lintTool(t, toolProject(t, tool, plainIndex+unique)), "PGA001")
			if len(fs) != 2 {
				t.Fatalf("want two findings, got %+v", fs)
			}
			for _, f := range fs {
				for _, w := range append(want, "INDEX CONCURRENTLY") {
					if !strings.Contains(f.Fix, w) {
						t.Errorf("fix lacks %q: %s", w, f.Fix)
					}
				}
				if strings.Contains(f.Fix, "pgairlock:no-transaction") {
					t.Errorf("fix names the pgairlock header: %s", f.Fix)
				}
			}
		})
	}
}

// #299: the same for PGA007, whatever put the statement in a transaction.
func TestLintFromSource_PGA007Fix(t *testing.T) {
	const cic = "CREATE INDEX CONCURRENTLY customers_x_idx ON public.customers (id);\n"
	flyway := toolProject(t, "flyway", cic)
	if err := os.WriteFile(filepath.Join(flyway[3], "V1__m.sql.conf"), []byte("executeInTransaction=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prisma := toolProject(t, "prisma", "SELECT 1;\n"+cic)
	prisma[5] = "7.3.0" // one call, one implicit transaction
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"flyway":       {flyway, "executeInTransaction=false in <script>.sql.conf"},
		"prisma":       {prisma, "alone in its own migration.sql"},
		"prisma BEGIN": {toolProject(t, "prisma", "BEGIN;\n"+cic+"COMMIT;\n"), "without BEGIN … COMMIT"},
		"drizzle":      {toolProject(t, "drizzle", cic), "outside Drizzle's migrator"},
	} {
		fs := byRule(lintTool(t, c.args), "PGA007")
		if len(fs) != 1 || !strings.Contains(fs[0].Fix, c.want) || strings.Contains(fs[0].Fix+fs[0].Message, "pgairlock:no-transaction") || strings.Contains(fs[0].Message, "explicit BEGIN") {
			t.Errorf("%s: want one finding whose fix says %q, got %+v", name, c.want, fs)
		}
	}
}

// An interrupted concurrent build leaves an invalid index, which IF NOT EXISTS
// keeps: the Drizzle fix must say to check for it.
func TestLintFromDrizzle_FixChecksIndexIsValid(t *testing.T) {
	for rule, sql := range map[string]string{"PGA001": plainIndex, "PGA007": strings.Replace(plainIndex, "INDEX", "INDEX CONCURRENTLY", 1)} {
		fs := byRule(lintTool(t, toolProject(t, "drizzle", sql)), rule)
		if len(fs) != 1 || !strings.Contains(fs[0].Fix, "pg_index.indisvalid") || !strings.Contains(fs[0].Fix, "drop it and build it again") {
			t.Errorf("%s: %+v", rule, fs)
		}
	}
}

// The next action offers the directive for a migration source too.
func TestLintFromSource_NextActionNamesIgnore(t *testing.T) {
	out, _, code := runCLI(t, nil, append([]string{"lint", "--json"}, toolProject(t, "flyway", plainIndex)...)...)
	if env := parseEnvelope(t, out); code != envelope.ExitFindings || !strings.Contains(env.NextAction, "pgairlock:ignore") {
		t.Fatalf("exit %d, next action %q", code, env.NextAction)
	}
}
