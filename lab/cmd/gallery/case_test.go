package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validCaseYAML = `id: demo-2025-01-02
title: Plain index build on a large table
source:
  url: https://example.com/postmortem
  published: 2025-01-02
  checked: 2026-12-01
summary: >-
  According to the report, an index was built without CONCURRENTLY.
reproduced: [write stall while a non-concurrent index builds]
not_reproduced: [connection pool exhaustion]
template: {name: gallery_demo, rows: 1000}
budget_ms: 200
files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql]
incident:
  file: V1__incident.sql
  undo: null
  queries: null
  expect:
    verdict: red
    broke:
      - attack: ATK-005b
        evidence: {kind: write_stall, table: public.events, min_margin: 2.0}
    lint: [PGA001]
fixed:
  file: V2__fixed.sql
  undo: null
  queries: null
  expect: {verdict: green}
reproducible: true
`

var caseFiles = map[string]string{
	"template.sql":       "CREATE TABLE events (id bigint PRIMARY KEY, kind text);\nINSERT INTO events VALUES (0, 'sentinel');\n",
	"V1__incident.sql":   "CREATE INDEX events_kind_idx ON events (kind);\n",
	"V2__fixed.sql":      "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY events_kind_idx ON events (kind);\n",
	"U1__incident.sql":   "DROP INDEX events_kind_idx;\n",
	"U2__fixed.sql":      "DROP INDEX events_kind_idx;\n",
	"queries/q001_x.sql": "SELECT kind FROM events WHERE id = 0;\n",
}

// writeCase writes a case directory named after the id in yaml, with the
// given extra files, and returns its path.
func writeCase(t *testing.T, yaml string, files ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo-2025-01-02")
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("case.yaml", yaml)
	for _, f := range files {
		body, ok := caseFiles[f]
		if !ok {
			body = "-- extra\n"
		}
		write(f, body)
	}
	return dir
}

var baseFiles = []string{"template.sql", "V1__incident.sql", "V2__fixed.sql"}

// G-AC3 and G-AC4: the schema and the inventory reject malformed cases.
func TestGalleryCaseSchema(t *testing.T) {
	r := strings.NewReplacer
	pageOnly := `id: demo-2025-01-02
title: Needs a replica
source: {url: https://example.com/postmortem, published: 2025-01-02, checked: 2026-12-01}
summary: According to the report, a replica fell behind.
why_not: needs a streaming replica
files: [case.yaml]
reproducible: false
`
	for _, tc := range []struct {
		name  string
		yaml  string
		files []string
		want  string // substring of the error; "" means valid
	}{
		{"valid", validCaseYAML, baseFiles, ""},
		{"valid with undo on both variants", r("files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql]", "files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql, U1__incident.sql, U2__fixed.sql]",
			"  undo: null\n  queries: null\n  expect:\n    verdict: red", "  undo: U1__incident.sql\n  queries: null\n  expect:\n    verdict: red",
			"  undo: null\n  queries: null\n  expect: {verdict: green}", "  undo: U2__fixed.sql\n  queries: null\n  expect: {verdict: green}").Replace(validCaseYAML),
			append(baseFiles, "U1__incident.sql", "U2__fixed.sql"), ""},
		{"valid page only", pageOnly, nil, ""},
		// Review of #293: the query loader takes the id before the first "_"
		// (q001_customer.sql → q001); q001.sql would become "q001.sql".
		{"query file without a description", r("files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql]", "files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql, queries/q001.sql]").Replace(validCaseYAML), append(baseFiles, "queries/q001.sql"), "files"},
		{"unknown key", validCaseYAML + "severity: high\n", baseFiles, "additional properties"},
		{"unknown key in expect", r("    lint: [PGA001]", "    lint: [PGA001]\n    note: x").Replace(validCaseYAML), baseFiles, "additional properties"},
		{"missing source.url", r("  url: https://example.com/postmortem\n", "").Replace(validCaseYAML), baseFiles, "url"},
		{"reproducible without incident and fixed", strings.Split(validCaseYAML, "incident:")[0] + "reproducible: true\n", baseFiles, "incident"},
		{"incident expect with neither broke nor lint", r("    broke:\n      - attack: ATK-005b\n        evidence: {kind: write_stall, table: public.events, min_margin: 2.0}\n    lint: [PGA001]\n", "").Replace(validCaseYAML), baseFiles, "broke"},
		{"fixed verdict not green", r("expect: {verdict: green}", "expect: {verdict: amber}").Replace(validCaseYAML), baseFiles, "green"},
		{"undo on one variant only", r("files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql]", "files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql, U1__incident.sql]",
			"  undo: null\n  queries: null\n  expect:\n    verdict: red", "  undo: U1__incident.sql\n  queries: null\n  expect:\n    verdict: red").Replace(validCaseYAML),
			append(baseFiles, "U1__incident.sql"), "undo"},
		{"unlisted file", validCaseYAML, append(baseFiles, "V3__extra.sql"), "V3__extra.sql is not listed"},
		{"unlisted query file", validCaseYAML, append(baseFiles, "queries/q001_x.sql"), "queries/q001_x.sql is not listed"},
		{"listed file missing", validCaseYAML, []string{"template.sql", "V1__incident.sql"}, "V2__fixed.sql does not exist"},
		{"stall evidence below margin 1", r("min_margin: 2.0", "min_margin: 0.5").Replace(validCaseYAML), baseFiles, "min_margin"},
		{"id differs from directory", r("id: demo-2025-01-02", "id: other-2025-01-02").Replace(validCaseYAML), baseFiles, "differs from the directory"},
		{"yaml alias", r("not_reproduced: [connection pool exhaustion]", "not_reproduced: &np [connection pool exhaustion]\nwhy: *np").Replace(validCaseYAML), baseFiles, "alias"},
		{"page only with migration files", r("files: [case.yaml]", "files: [case.yaml, V1__incident.sql]").Replace(pageOnly), []string{"V1__incident.sql"}, "files"},
		{"page only with incident", pageOnly + "incident: {file: V1__incident.sql, expect: {verdict: red, lint: [PGA001]}}\n", nil, "jsonschema"},
		{"page only without why_not", r("why_not: needs a streaming replica\n", "").Replace(pageOnly), nil, "why_not"},
		{"reproducible with why_not", validCaseYAML + "why_not: x\n", baseFiles, "jsonschema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadCase(writeCase(t, tc.yaml, tc.files...))
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("valid case rejected: %v", err)
			case tc.want != "" && err == nil:
				t.Fatalf("invalid case accepted, want an error containing %q", tc.want)
			case tc.want != "" && !strings.Contains(err.Error(), tc.want):
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// Every committed case validates (no database needed).
func TestGalleryCommittedCasesValid(t *testing.T) {
	cases, err := LoadAll(filepath.Join("..", "..", "gallery"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no gallery cases found")
	}
}

// A file directly under the gallery root is not a case.
func TestGalleryRootFileRejected(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAll(root); err == nil || !strings.Contains(err.Error(), "not a case directory") {
		t.Fatalf("err = %v", err)
	}
}
