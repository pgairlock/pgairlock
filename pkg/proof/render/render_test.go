package render

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var update = flag.Bool("update", false, "rewrite golden files")

func loadExample(t *testing.T, verdict string) proof.Proof {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "examples", "proof-"+verdict+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var p proof.Proof
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s (run go test ./pkg/proof/render -update): %v", path, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden file; run with -update after review.\n--- got ---\n%s", name, got)
	}
}

// Statement lines for the examples: every example has one statement on line 1 of its file.
func exampleLines(p proof.Proof) map[StatementRef]int {
	m := map[StatementRef]int{}
	for _, st := range p.Change.Statements {
		m[StatementRef{File: st.File, N: st.N}] = 1
	}
	return m
}

func lintFixture() ([]Rule, []Finding) {
	rules := []Rule{{ID: "PGA001", Name: "index-without-concurrently", Short: "CREATE INDEX without CONCURRENTLY blocks writes", Level: LevelError}}
	findings := []Finding{
		{RuleID: "PGA001", Level: LevelError, Message: "CREATE INDEX without CONCURRENTLY holds SHARE and blocks writes. Use CREATE INDEX CONCURRENTLY in a -- pgairlock:no-transaction file.",
			File: "V2__idx.sql", StartLine: 1, Statement: "CREATE INDEX customer_interactions_customer_id_idx ON public.customer_interactions (customer_id);"},
		{RuleID: "PGA001", Level: LevelError, Message: "finding without a file location is not reported", Statement: "CREATE INDEX x ON t (a)"},
	}
	return rules, findings
}

func TestMarkdownGolden(t *testing.T) {
	for _, v := range []string{"red", "amber", "green"} {
		t.Run(v, func(t *testing.T) {
			golden(t, "proof-"+v+".md", []byte(Markdown(loadExample(t, v))))
		})
	}
}

func TestMarkdownMeasuredValueNextToBudget(t *testing.T) {
	red := Markdown(loadExample(t, "red"))
	if !strings.Contains(red, "write stall 1,580 ms vs budget 200 ms (O-7)") {
		t.Errorf("red proof must show measured value next to budget:\n%s", red)
	}
	amber := Markdown(loadExample(t, "amber"))
	for _, want := range []string{
		"read stall ≥ 150 ms vs budget 200 ms (O-1)", // lower bound within budget: at risk
		"write probe error: write probe connection reset by peer (O-3)",
	} {
		if !strings.Contains(amber, want) {
			t.Errorf("amber proof must contain %q:\n%s", want, amber)
		}
	}
	green := Markdown(loadExample(t, "green"))
	if strings.Contains(green, "vs budget") && strings.Contains(green, "At risk") {
		t.Errorf("green proof lists no at-risk invariants:\n%s", green)
	}
}

func TestMarkdownCarriesMarkerLabelAndFingerprints(t *testing.T) {
	p := loadExample(t, "red")
	md := Markdown(p)
	if !strings.HasPrefix(md, Marker+"\n") {
		t.Errorf("markdown must start with the hidden marker %q", Marker)
	}
	for _, want := range []string{proof.Label, "RED", "Tried", "Expected", "Got", "Not checked", "Warnings", ShortSHA(p.ProofDigest), ShortSHA(p.ManifestSHA)} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q", want)
		}
	}
}

// Untrusted text (reports, warnings, SQL, model notes) must not become active markdown or mentions.
func TestMarkdownNeutralizesUntrustedText(t *testing.T) {
	p := loadExample(t, "red")
	evil := "see [here](https://evil.example) ![x](https://evil.example/i.png) <script>alert(1)</script> @octocat\n## heading | pipe"
	p.Attacks[0].Report = evil
	p.NotChecked = append(p.NotChecked, proof.NotChecked{What: evil, Why: evil})
	p.AINotes = []proof.AINote{{Text: evil, Cites: []string{"O-7"}}}
	p.Change.Statements[0].SQL = "SELECT 1 ``` x"
	md := Markdown(p)
	if !strings.Contains(md, "```` SELECT 1 ``` x ````") {
		t.Errorf("SQL must stay inside a code span longer than any backtick run")
	}
	for _, bad := range []string{"](https://evil", "<script>", "@octocat", "\n## heading"} {
		if strings.Contains(md, bad) {
			t.Errorf("untrusted text rendered actively: found %q", bad)
		}
	}
}

func TestFormatNumber(t *testing.T) {
	for in, want := range map[proof.Number]string{"1580": "1,580", "200": "200", "1234567.5": "1,234,567.5", "-1000": "-1,000", "0": "0"} {
		if got := formatNumber(in); got != want {
			t.Errorf("formatNumber(%s) = %s, want %s", in, got, want)
		}
	}
}

// Huge exponents are not expanded (bounded work) and stay as written.
func TestHugeExponentIsNotExpanded(t *testing.T) {
	if _, ok := ratOf("1e999999999"); ok {
		t.Error("1e999999999 must not be parsed exactly")
	}
	if got := formatNumber("1e999999999"); got != "1e999999999" {
		t.Errorf("formatNumber = %s", got)
	}
	if got := formatNumber("1.58e3"); got != "1,580" {
		t.Errorf("formatNumber(1.58e3) = %s", got)
	}
}

func sarifFor(t *testing.T, v string) []byte {
	t.Helper()
	p := loadExample(t, v)
	rules, findings := lintFixture()
	if v != "red" {
		findings = nil
	}
	b, err := SARIF(SARIFInput{ToolVersion: "0.0.0-test", Verdict: p.Verdict, Rules: rules, Findings: append(findings, ProofFindings(p, exampleLines(p))...)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSARIFGoldenAndSchema(t *testing.T) {
	c := jsonschema.NewCompiler()
	schemaDoc, err := jsonschema.UnmarshalJSON(mustOpen(t, filepath.Join("testdata", "sarif-schema-2.1.0.json")))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddResource("sarif-schema-2.1.0.json", schemaDoc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("sarif-schema-2.1.0.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"red", "amber", "green"} {
		t.Run(v, func(t *testing.T) {
			b := sarifFor(t, v)
			var log struct {
				Runs []struct {
					Properties struct {
						Label   string `json:"label"`
						Verdict string `json:"verdict"`
					} `json:"properties"`
				} `json:"runs"`
			}
			if err := json.Unmarshal(b, &log); err != nil {
				t.Fatal(err)
			}
			if len(log.Runs) != 1 {
				t.Fatalf("want one SARIF run, got %d", len(log.Runs))
			}
			if got := log.Runs[0].Properties.Label; got != proof.Label {
				t.Errorf("run.properties.label = %q, want %q", got, proof.Label)
			}
			// Amber and green proofs both have zero results; only the verdict tells them apart.
			if got := log.Runs[0].Properties.Verdict; got != v {
				t.Errorf("run.properties.verdict = %q, want %q", got, v)
			}
			golden(t, "proof-"+v+".sarif.json", b)
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if err := sch.Validate(doc); err != nil {
				t.Fatalf("SARIF does not validate against the 2.1.0 schema: %v", err)
			}
		})
	}
}

// A lint-only log (no proof) has no verdict and must not claim one.
func TestSARIFWithoutVerdictOmitsIt(t *testing.T) {
	rules, findings := lintFixture()
	b, err := SARIF(SARIFInput{Rules: rules, Findings: findings})
	if err != nil {
		t.Fatal(err)
	}
	var log struct {
		Runs []struct {
			Properties map[string]any `json:"properties"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(b, &log); err != nil {
		t.Fatal(err)
	}
	if _, ok := log.Runs[0].Properties["verdict"]; ok {
		t.Errorf("lint-only SARIF must not carry a verdict: %v", log.Runs[0].Properties)
	}
	if log.Runs[0].Properties["label"] != proof.Label {
		t.Errorf("label missing: %v", log.Runs[0].Properties)
	}
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestSARIFOnlyFindingsWithLocation(t *testing.T) {
	var log sarifLog
	if err := json.Unmarshal(sarifFor(t, "red"), &log); err != nil {
		t.Fatal(err)
	}
	res := log.Runs[0].Results
	if len(res) != 3 { // PGA001 lint + write_stall_budget invariant + ATK-005b attack; the unlocated lint finding is dropped
		t.Fatalf("want 3 located results, got %d", len(res))
	}
	for _, r := range res {
		if len(r.Locations) != 1 || r.Locations[0].PhysicalLocation.ArtifactLocation.URI == "" {
			t.Errorf("result %s has no file location", r.RuleID)
		}
	}
	rules := map[string]string{}
	for _, r := range log.Runs[0].Tool.Driver.Rules {
		rules[r.ID] = r.HelpURI
	}
	for _, id := range []string{"PGA001", "write_stall_budget", "ATK-005b"} {
		if !strings.HasPrefix(rules[id], "https://") {
			t.Errorf("rule %s needs a helpUri, got %q", id, rules[id])
		}
	}
	var green sarifLog
	if err := json.Unmarshal(sarifFor(t, "green"), &green); err != nil {
		t.Fatal(err)
	}
	if n := len(green.Runs[0].Results); n != 0 {
		t.Errorf("green proof without lint findings must have 0 results, got %d", n)
	}
}

func TestFingerprintStableAndDistinct(t *testing.T) {
	a := Fingerprint("PGA001", "V2__idx.sql", "CREATE INDEX  i ON t (a);")
	b := Fingerprint("PGA001", "V2__idx.sql", "-- note\nCREATE INDEX i\n  ON t (a)")
	if a != b {
		t.Errorf("whitespace, comments and trailing semicolon must not change the fingerprint: %s vs %s", a, b)
	}
	for _, other := range []string{
		Fingerprint("PGA002", "V2__idx.sql", "CREATE INDEX i ON t (a)"),
		Fingerprint("PGA001", "V3__idx.sql", "CREATE INDEX i ON t (a)"),
		Fingerprint("PGA001", "V2__idx.sql", "CREATE INDEX i ON t (b)"),
	} {
		if other == a {
			t.Errorf("rule, file and statement must all contribute to the fingerprint")
		}
	}
}

// Markdown is both the downloadable report and the PR-comment body. Inject
// raw text at the rendering boundary so upstream sanitization cannot mask gaps.
func TestHostileAINotesAndRejectionReasonsRenderInert(t *testing.T) {
	payloads := []string{
		`<img src=x onerror="alert(1)">`,
		`[x](javascript:alert(1))`,
		`![x](https://evil.example/image.png)`,
		`<script>alert(1)</script> @mention`,
		"bidi\u202e\u202c isolate\u2066\u2069 zero\u200b\u200c\u200d\u2060\ufeff",
	}
	for _, field := range []string{"ai_note", "rejection_reason", "rejection_warning"} {
		for _, payload := range payloads {
			t.Run(field+"/"+payload, func(t *testing.T) {
				p := loadExample(t, "red")
				before, err := SARIF(SARIFInput{Findings: ProofFindings(p, exampleLines(p))})
				if err != nil {
					t.Fatal(err)
				}
				switch field {
				case "ai_note":
					p.AINotes = []proof.AINote{{Text: "Hostile note: " + payload, Cites: []string{"O-7"}}}
				case "rejection_reason":
					p.NotChecked = append(p.NotChecked, proof.NotChecked{What: "Rejected scenario", Why: payload})
				case "rejection_warning":
					p.Warnings = append(p.Warnings, proof.Warning{What: "Rejected note: " + payload, Evidence: []string{"O-7"}})
				}
				md := Markdown(p)
				// Neutralization must preserve readable evidence, not drop it.
				for raw, escaped := range map[string]string{
					"<img": "&lt;img", "[x]": `\[x\]`, "@mention": "&#64;mention",
					"\u202e": `\\u{202E}`, "\u200b": `\\u{200B}`,
				} {
					if strings.Contains(payload, raw) && !strings.Contains(md, escaped) {
						t.Errorf("missing readable escaped text %q", escaped)
					}
				}
				for _, active := range []string{"<img", "<script", "[x]", "@mention", "\u202e", "\u202c", "\u2066", "\u2069", "\u200b", "\u200c", "\u200d", "\u2060", "\ufeff"} {
					if strings.Contains(md, active) {
						t.Errorf("Markdown/PR comment contains active text %q", active)
					}
				}
				if !strings.HasPrefix(md, Marker+"\n") || !strings.Contains(md, "(O-7)") {
					t.Error("PR marker or evidence citation lost")
				}
				// Negative SARIF test: notes/rejection reasons must never become
				// findings, and existing code-generated reports must be unchanged.
				after, err := SARIF(SARIFInput{Findings: ProofFindings(p, exampleLines(p))})
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(before, after) {
					t.Error("model text changed SARIF findings")
				}
				var log sarifLog
				if err := json.Unmarshal(after, &log); err != nil {
					t.Fatal(err)
				}
				if len(log.Runs[0].Results) == 0 {
					t.Fatal("expected baseline findings")
				}
				for _, result := range log.Runs[0].Results {
					if strings.Contains(result.Message.Text, payload) {
						t.Error("hostile text leaked into decoded SARIF message")
					}
				}
			})
		}
	}
}

// An invariant without a subject suffix compares observations on any table (proof.checkBudget),
// so the renderers must show them too; the probe direction still has to match.
func TestMeasuredEmptySubjectMatchesAnyTable(t *testing.T) {
	p := loadExample(t, "red")
	p.Invariants[0].ID = "write_stall_budget"
	p.Invariants[0].Evidence = []string{"O-1", "O-7"} // O-1 is a read probe: never a write stall
	obs := map[string]proof.Observation{}
	for _, o := range p.Observations {
		obs[o.ID] = o
	}
	if got, want := measuredCell(p.Invariants[0], obs), "1,580 ms (O-7)"; got != want {
		t.Errorf("measured cell = %q, want %q", got, want)
	}
	if md := Markdown(p); !strings.Contains(md, "write stall 1,580 ms vs budget 200 ms (O-7)") {
		t.Errorf("verdict reasons must cite the measured value:\n%s", md)
	}
	p.Invariants[0].ID = "write_stall_budget.public.other"
	if got := measuredCell(p.Invariants[0], obs); got != "—" {
		t.Errorf("named subject must require the same table, got %q", got)
	}
}
