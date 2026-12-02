package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
)

// Every registered rule and attack gets a page with its bad and good example,
// and the CLI and MCP references list every command and tool.
func TestGenerateCoversRegistries(t *testing.T) {
	out := t.TempDir()
	if err := generate(out); err != nil {
		t.Fatal(err)
	}
	check := func(path string, wants ...string) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.HasPrefix(s, "---\ntitle: ") {
			t.Errorf("%s: missing frontmatter", path)
		}
		for _, w := range wants {
			if !strings.Contains(s, w) {
				t.Errorf("%s: missing %q", path, w)
			}
		}
		if strings.Contains(s, "-style alias") {
			t.Errorf("%s: aliases must be shown neutrally", path)
		}
	}
	for _, r := range lint.Rules() {
		check(filepath.Join(out, "rules", strings.ToLower(r.ID())+".md"), "## Bad example", "## Good example", "```sql")
	}
	for _, a := range attack.All() {
		check(filepath.Join(out, "attacks", strings.ToLower(a.ID())+".md"), "## Bad example", "## Good example")
	}
	check(filepath.Join(out, "cli.md"), "pgairlock lint", "pgairlock rehearse", "pgairlock prove", "pgairlock doctor", "pgairlock mcp", "| 4 |",
		"--from TOOL --dir DIR", "--tool-version")
	check(filepath.Join(out, "mcp-tools.md"), "`propose_change`", "`get_proof`", "`describe_schema`", "Input schema")
	b, _ := os.ReadFile(filepath.Join(out, "mcp-tools.md"))
	for _, forbidden := range []string{"`approve", "`apply"} {
		if strings.Contains(string(b), "## "+forbidden) {
			t.Errorf("MCP reference lists a forbidden tool %s", forbidden)
		}
	}
}
