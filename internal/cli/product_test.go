package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
	"github.com/pgairlock/pgairlock/schema"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files in testdata/")

const (
	redFixture   = "../../action/test/fixtures/red/V4__idx.sql"
	greenFixture = "../../action/test/fixtures/green/V3__col.sql"
	examples     = "../../schema/examples"
)

func runCLI(t *testing.T, env map[string]string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(context.Background(), args, Deps{
		Stdout: &out, Stderr: &errb, OSUser: "tester",
		Now:    func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) },
		Getenv: func(k string) string { return env[k] },
	})
	return out.String(), errb.String(), code
}

var requestIDRe = regexp.MustCompile(`"request_id": "cli-[0-9a-f]+"`)

// normalize removes the per-run request id so --json output can be compared to a golden file.
func normalize(s string) string { return requestIDRe.ReplaceAllString(s, `"request_id": "cli-X"`) }

func goldenJSON(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	got = normalize(got)
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (go test ./internal/cli -update): %v", path, err)
	}
	if got != string(want) {
		t.Errorf("%s differs from golden:\n%s", name, got)
	}
	parseEnvelope(t, got)
}

// Unmarshal rejects both a second JSON value and any trailing non-JSON data.
func parseEnvelope(t *testing.T, out string) envelope.Envelope {
	t.Helper()
	var env envelope.Envelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("stdout must be exactly one JSON envelope: %v\n%s", err, out)
	}
	if err := schema.Validate("envelope.v1.json", []byte(out)); err != nil {
		t.Fatalf("stdout violates the envelope schema: %v\n%s", err, out)
	}
	return env
}

func assertRefusal(t *testing.T, out, wantCode string) {
	t.Helper()
	env := parseEnvelope(t, out)
	if env.OK || env.Error == nil || env.Error.Code != wantCode {
		t.Fatalf("want refusal code %q, got %s", wantCode, out)
	}
	if strings.TrimSpace(env.NextAction) == "" {
		t.Errorf("refusal must include a non-empty next_action: %s", out)
	}
}

func TestLintJSONGoldenAndExitCodes(t *testing.T) {
	out, _, code := runCLI(t, nil, "lint", "--json", redFixture)
	if code != 1 {
		t.Errorf("lint red fixture: exit %d, want 1 (findings)", code)
	}
	goldenJSON(t, "lint-red.json", out)

	out, _, code = runCLI(t, nil, "lint", "--format", "json", greenFixture)
	if code != 0 {
		t.Errorf("lint green fixture: exit %d, want 0", code)
	}
	goldenJSON(t, "lint-green.json", out)
}

func TestLintSARIF(t *testing.T) {
	out, _, code := runCLI(t, nil, "lint", "--format", "sarif", redFixture)
	if code != 1 || !strings.Contains(out, `"ruleId": "PGA007"`) || !strings.Contains(out, render.FingerprintKey) {
		t.Errorf("exit %d, sarif:\n%s", code, out)
	}
	schemaPath := filepath.Join("..", "..", "pkg", "proof", "render", "testdata", "sarif-schema-2.1.0.json")
	compiler := jsonschema.NewCompiler()
	sch, err := compiler.Compile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(doc); err != nil {
		t.Fatalf("CLI SARIF does not validate against the 2.1.0 schema: %v", err)
	}
	var log struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Rules []struct {
						ID      string `json:"id"`
						HelpURI string `json:"helpUri"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(out), &log); err != nil {
		t.Fatal(err)
	}
	if len(log.Runs) != 1 || len(log.Runs[0].Tool.Driver.Rules) == 0 {
		t.Fatal("expected one SARIF run with rule metadata")
	}
	for _, rule := range log.Runs[0].Tool.Driver.Rules {
		u, err := url.Parse(rule.HelpURI)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			t.Errorf("rule %s needs an HTTPS helpUri, got %q", rule.ID, rule.HelpURI)
		}
	}
}

func TestPlanJSONGolden(t *testing.T) {
	out, _, code := runCLI(t, nil, "plan", "--json", greenFixture)
	if code != 0 {
		t.Errorf("plan: exit %d", code)
	}
	goldenJSON(t, "plan-green.json", out)
}

func TestProveRendersExampleProofsWithVerdictExitCodes(t *testing.T) {
	for verdict, want := range map[string]int{"red": 1, "amber": 3, "green": 0} {
		p := filepath.Join(examples, "proof-"+verdict+".json")
		out, stderr, code := runCLI(t, nil, "prove", "--proof", p, "--format", "md")
		if code != want {
			t.Errorf("%s: exit %d, want %d (%s)", verdict, code, want, stderr)
		}
		golden, err := os.ReadFile(filepath.Join("..", "..", "pkg", "proof", "render", "testdata", "proof-"+verdict+".md"))
		if err != nil {
			t.Fatal(err)
		}
		if out != string(golden) {
			t.Errorf("%s: markdown differs from the renderer golden", verdict)
		}
	}
	out, _, code := runCLI(t, nil, "prove", "--json", "--proof", filepath.Join(examples, "proof-amber.json"), "--format", "sarif")
	if code != 3 {
		t.Errorf("amber sarif: exit %d", code)
	}
	goldenJSON(t, "prove-amber-sarif.json", out)
}

func TestProveRejectsTamperedProof(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(examples, "proof-red.json"))
	if err != nil {
		t.Fatal(err)
	}
	tampered := filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(tampered, bytes.Replace(b, []byte(`"verdict": "red"`), []byte(`"verdict": "green"`), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, code := runCLI(t, nil, "prove", "--json", "--proof", tampered, "--format", "md")
	if code != 2 || !strings.Contains(out, "observations give red") {
		t.Errorf("tampered verdict must be refused: exit %d\n%s", code, out)
	}
}

func TestUsageErrorsExit2(t *testing.T) {
	cases := [][]string{
		{"lint", "--format", "xml", redFixture},
		{"lint"},
		{"plan"},
		{"lint", "--unknown"},
		{"rehearse", "unexpected"},
		{"rehearse", "--json"},
		{"prove", "--json"},
		{"prove", "--json", "--out", t.TempDir(), "--", redFixture, greenFixture},
		{"prove", "--json", "--out", t.TempDir(), "--", "--help"},
		{"rehearse", "--json", "--file", greenFixture, "--budget", "a=100", "--budget", "b=200"},
		{"rehearse", "--json", "--file", greenFixture, "--workload", "does-not-exist.yaml"},
		{"rehearse", "--json", "--file", greenFixture, "--workload", greenFixture}, // not a workload
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if _, stderr, code := runCLI(t, nil, args...); code != 2 {
				t.Errorf("%v: exit %d, want 2 (%s)", args, code, stderr)
			}
			jsonArgs := append([]string{args[0], "--json"}, args[1:]...)
			out, stderr, code := runCLI(t, nil, jsonArgs...)
			if code != 2 {
				t.Errorf("%v: exit %d, want 2 (%s)", jsonArgs, code, stderr)
			}
			assertRefusal(t, out, "usage")
		})
	}
}

func TestProductFlagErrorsHonorJSONAfterError(t *testing.T) {
	for _, command := range []string{"lint", "plan", "rehearse", "prove", "diff"} {
		for _, flags := range [][]string{
			{"--unknown", "--json"},
			{"--unknown", "--json=true"},
			{"--json=false", "--unknown", "--json"},
		} {
			args := append([]string{command}, flags...)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				out, stderr, code := runCLI(t, nil, args...)
				if code != 2 || stderr != "" {
					t.Errorf("exit %d, stderr %q; want exit 2 and empty stderr", code, stderr)
				}
				assertRefusal(t, out, "usage")
			})
		}
	}
	out, stderr, code := runCLI(t, nil, "rehearse", "--lab-port=invalid", "--json")
	if code != 2 || stderr != "" {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	assertRefusal(t, out, "usage")
}

func TestUsageJSONOptOutAndBoundaries(t *testing.T) {
	for _, args := range [][]string{
		{"version", "--json"},
		{"lab", "init", "--json"},
		{"admin", "--json"},
		{"serve", "--json"},
		{"lint", "--unknown", "--json=false"},
		{"lint", "--json", "--unknown", "--json=false"},
		{"plan", "--unknown", "--", "--json"},
		{"prove", "--out", "--json", "--unknown"}, // --json is a string flag value
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, stderr, code := runCLI(t, nil, args...)
			if code != 2 || out != "" || stderr == "" {
				t.Errorf("exit %d, stdout %q, stderr %q; want text usage error", code, out, stderr)
			}
		})
	}
}

// The CLI only connects to the local lab: any other DSN is refused before a connection is made.
func TestRehearseRefusesNonLabDSN(t *testing.T) {
	for _, dsn := range []string{
		"postgres://app:secret@db.prod.internal:5432/postgres",
		"postgres://postgres:lab@127.0.0.1:55432/orders",                   // not the maintenance database
		"postgres://postgres:lab@127.0.0.1:6543/postgres",                  // not the lab port
		"host=127.0.0.1,10.1.2.3 port=55432 dbname=postgres user=postgres", // fallback host
	} {
		out, _, code := runCLI(t, nil, "rehearse", "--json", "--lab-dsn", dsn, "--file", greenFixture)
		if code != 4 {
			t.Errorf("%s: exit %d, want 4 policy_refused\n%s", dsn, code, out)
		}
		assertRefusal(t, out, "policy_refused")
		if strings.Contains(out, "secret") {
			t.Errorf("DSN password leaked: %s", out)
		}
	}
	// A valid --workload is accepted; the lab check still refuses the target.
	out, _, code := runCLI(t, nil, "rehearse", "--json", "--lab-dsn", "postgres://app@prod:5432/postgres", "--file", greenFixture, "--workload", "../../lab/workload.yaml")
	if code != 4 {
		t.Errorf("--workload: exit %d, want 4 policy_refused\n%s", code, out)
	}
	out, _, code = runCLI(t, map[string]string{EnvLabDSN: "postgres://x@prod:5432/postgres"}, "prove", "--json", "--out", t.TempDir(), "--", greenFixture)
	if code != 4 {
		t.Errorf("prove via $%s: exit %d, want 4\n%s", EnvLabDSN, code, out)
	}
	assertRefusal(t, out, "policy_refused")
}

func TestRehearseClosedLabPortExit5(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	dsn := "postgres://postgres:lab@127.0.0.1:" + strconv.Itoa(port) + "/postgres?sslmode=disable&connect_timeout=1"
	out, stderr, code := runCLI(t, nil, "rehearse", "--json", "--lab-dsn", dsn,
		"--lab-port", strconv.Itoa(port), "--file", greenFixture)
	if code != 5 {
		t.Errorf("closed lab port: exit %d, want 5 (%s)", code, stderr)
	}
	assertRefusal(t, out, "environment")
	env := parseEnvelope(t, out)
	if !strings.Contains(env.Error.Message, "cannot connect to the lab") {
		t.Errorf("expected connection failure, got %s", out)
	}
}

// The real binary speaks MCP over stdio and lists exactly the propose-only tools.
func TestMCPStdioHandshakeWithRealBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "pgairlock")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/pgairlock")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "mcp", "--dir", t.TempDir(), "--project", "demo")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	want := "describe_schema,get_proof,lint_migration,list_attacks,list_changes,list_rules,propose_change,rehearse_change"
	if strings.Join(names, ",") != want {
		t.Fatalf("tools %v, want %s", names, want)
	}
	if !strings.Contains(cs.InitializeResult().Instructions, "cannot approve") {
		t.Error("server instructions missing")
	}

	// propose_change stores the change locally; list_changes sees it.
	call := func(name string, args map[string]any) map[string]any {
		r, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(r.StructuredContent)
		var env map[string]any
		_ = json.Unmarshal(b, &env)
		return env
	}
	env := call("propose_change", map[string]any{"title": "add note", "files": []map[string]any{
		{"name": "V3__col.sql", "role": "forward", "sql": "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN note text;\n"}}})
	if env["ok"] != true {
		t.Fatalf("propose_change: %v", env)
	}
	env = call("list_changes", nil)
	if b, _ := json.Marshal(env["data"]); !strings.Contains(string(b), `"id":"CR-1"`) {
		t.Fatalf("list_changes: %s", b)
	}
	env = call("lint_migration", map[string]any{"filename": "V4__idx.sql", "sql": "CREATE INDEX CONCURRENTLY i ON t (a);"})
	if b, _ := json.Marshal(env["data"]); !strings.Contains(string(b), "PGA007") {
		t.Fatalf("lint_migration: %s", b)
	}
}

const diffOld, diffNew = "testdata/diff/old.sql", "testdata/diff/new.sql"

func TestDiffJSONGolden(t *testing.T) {
	out, stderr, code := runCLI(t, nil, "diff", "--json", diffOld, diffNew)
	if code != 1 { // the derived DDL sets no lock_timeout (PGA006 errors)
		t.Errorf("diff: exit %d, want 1 (%s)", code, stderr)
	}
	goldenJSON(t, "diff/diff.json", out)
}

// The derived statements go through plan and lint: drops of indexes and
// constraints are modeled from the old dump, and a drop+add that may be a
// rename carries PGA010.
func TestDiffPlansAndLintsTheDerivedStatements(t *testing.T) {
	out, _, _ := runCLI(t, nil, "diff", diffOld, diffNew)
	for _, want := range []string{
		"DROP INDEX public.customers_email_idx;\n--   drop_index  ACCESS EXCLUSIVE  requires read_stall_budget, write_stall_budget, ATK-005a, ATK-006, rows_preserved, data_preserved\n",
		"--   drop_constraint  ACCESS EXCLUSIVE  requires read_stall_budget",
		"-- PGA010 warning: ADD COLUMN created_at and DROP COLUMN legacy_code on public.customers",
		"-- PGA010 warning: CREATE TABLE public.refunds and DROP TABLE public.audit_log",
		"-- PGA006 error: ACCESS EXCLUSIVE lock on public.orders without a lock_timeout in force",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "(unknown)") {
		t.Errorf("every derived statement must be modeled:\n%s", out)
	}
}

func TestDiffTextPrintsStatementsAndUnknowns(t *testing.T) {
	out, stderr, code := runCLI(t, nil, "diff", diffOld, diffNew)
	if code != 1 {
		t.Fatalf("exit %d, want 1 (%s)", code, stderr)
	}
	for _, want := range []string{
		"ALTER TABLE public.orders ALTER COLUMN amount TYPE numeric(12, 2);\n",
		"DROP TABLE public.audit_log;\n",
		"ALTER TABLE public.customers ALTER COLUMN email SET NOT NULL;\n",
		"-- PGA011 error: SET NOT NULL on public.customers.email",
		"-- unknown (old line 9): not modeled by diff; only in the old dump: CREATE SEQUENCE public.orders_id_seq\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(stderr, "not derived") {
		t.Errorf("stderr must say that differences were not derived: %q", stderr)
	}
}

func TestDiffUnreadableFileIsOneEnvelope(t *testing.T) {
	out, _, code := runCLI(t, nil, "diff", "--json", diffOld, "testdata/diff/missing.sql")
	if code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	assertRefusal(t, out, "invalid_input")
	out, _, code = runCLI(t, nil, "diff", "--json", diffOld)
	if code != 2 {
		t.Errorf("one argument: exit %d, want 2", code)
	}
	assertRefusal(t, out, "usage")
}

func TestLintFindingCarriesSafeAlternative(t *testing.T) {
	file := filepath.Join(t.TempDir(), "V1__idx.sql")
	if err := os.WriteFile(file, []byte("CREATE INDEX idx ON users(email);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const wantFix = "CREATE INDEX CONCURRENTLY"
	const wantHeader = "-- pgairlock:no-transaction"

	out, _, code := runCLI(t, nil, "lint", "--json", file)
	if code != 1 {
		t.Errorf("lint --json: exit %d, want 1", code)
	}
	type findingJSON struct {
		Rule string `json:"rule"`
		Line int    `json:"line"`
		Fix  string `json:"fix"`
	}
	var env struct {
		Data struct {
			Findings []findingJSON `json:"findings"`
		} `json:"data"`
	}
	parseEnvelope(t, out)
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(env.Data.Findings, func(f findingJSON) bool { return f.Rule == "PGA001" })
	if i < 0 {
		t.Fatalf("want a PGA001 finding, got %s", out)
	}
	f := env.Data.Findings[i]
	if f.Line != 1 || !strings.Contains(f.Fix, wantFix) || !strings.Contains(f.Fix, wantHeader) {
		t.Errorf("finding %+v: want PGA001 on line 1 with a fix naming %q and %q", f, wantFix, wantHeader)
	}

	text, _, code := runCLI(t, nil, "lint", file)
	if code != 1 || !strings.Contains(text, "PGA001") || !strings.Contains(text, ":1: ") || !strings.Contains(text, "fix: "+f.Fix) {
		t.Errorf("lint text: exit %d, want 1 and the fix line:\n%s", code, text)
	}

	sarif, _, code := runCLI(t, nil, "lint", "--format", "sarif", file)
	if code != 1 || !strings.Contains(sarif, `"ruleId": "PGA001"`) || !strings.Contains(sarif, "Fix: "+f.Fix) {
		t.Errorf("lint sarif: exit %d, want 1 and the fix in the result message:\n%s", code, sarif)
	}
}

// An ignored finding stays in the --json result with status "ignored" and the
// directive's reason, does not fail the exit code and is kept out of SARIF.
func TestLintIgnoredFindingIsReportedButDoesNotFail(t *testing.T) {
	file := filepath.Join(t.TempDir(), "V1__idx.sql")
	sql := "-- pgairlock:no-transaction\nSET lock_timeout = '1s';\n-- pgairlock:ignore PGA001 reason=\"empty table\"\nCREATE INDEX idx ON users(email);\n"
	if err := os.WriteFile(file, []byte(sql), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, code := runCLI(t, nil, "lint", "--json", file)
	if code != 0 {
		t.Errorf("lint --json: exit %d, want 0 (only ignored findings):\n%s", code, out)
	}
	type findingJSON struct {
		Rule   string  `json:"rule"`
		Line   int     `json:"line"`
		Status *string `json:"status"`
		Reason string  `json:"reason"`
	}
	var env struct {
		Data struct {
			Findings []findingJSON `json:"findings"`
		} `json:"data"`
	}
	parseEnvelope(t, out)
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(env.Data.Findings, func(f findingJSON) bool { return f.Rule == "PGA001" })
	if i < 0 {
		t.Fatalf("want the ignored PGA001 finding in the result, got %s", out)
	}
	if f := env.Data.Findings[i]; f.Status == nil || *f.Status != "ignored" || f.Reason != "empty table" || f.Line != 4 {
		t.Errorf("finding %s: want status ignored, reason %q on line 4", out, "empty table")
	}
	for _, f := range env.Data.Findings {
		if f.Status == nil || *f.Status != "ignored" {
			t.Errorf("unexpected active finding %+v in %s", f, out)
		}
	}

	text, _, code := runCLI(t, nil, "lint", file)
	if code != 0 || !strings.Contains(text, "PGA001 error ignored (empty table): ") || !strings.Contains(text, "0 finding(s), 1 ignored") {
		t.Errorf("lint text: exit %d, want 0 and the ignored line:\n%s", code, text)
	}

	sarif, _, code := runCLI(t, nil, "lint", "--format", "sarif", file)
	if code != 0 || strings.Contains(sarif, `"ruleId": "PGA001"`) {
		t.Errorf("lint sarif: exit %d, want 0 and no result for the ignored PGA001:\n%s", code, sarif)
	}
}
