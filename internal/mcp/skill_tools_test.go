package mcp

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// toolChain returns the tool names of the skill's MCP workflow line
// (`a` → `b` → …), the only place the skill names MCP tools.
func toolChain(text string) []string {
	var out []string
	chain := regexp.MustCompile("`[a-z_]+`(?:\\s*→\\s*`[a-z_]+`)+")
	for _, c := range chain.FindAllString(text, -1) {
		for _, m := range regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(c, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

// Issue #34: every MCP tool the agent skill tells an agent to call exists on
// the server, and the skill names no approve or apply tool.
func TestSkillMCPToolsExist(t *testing.T) {
	b, err := os.ReadFile("../../skills/safe-postgres-migrations/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	named := toolChain(string(b))
	if len(named) < 3 {
		t.Fatalf("found %v in the skill's MCP workflow line; did its format change?", named)
	}
	res, err := connect(t, &fakeBackend{}, nil).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	for _, tool := range res.Tools {
		have = append(have, tool.Name)
	}
	for _, n := range append(named, "no_such_tool") {
		exists := slices.Contains(have, n)
		if n == "no_such_tool" {
			if exists {
				t.Fatal("the check cannot tell a missing tool")
			}
			continue
		}
		if !exists {
			t.Errorf("the skill names MCP tool %q, which the server does not offer (tools: %v)", n, have)
		}
		if strings.Contains(n, "approve") || strings.Contains(n, "apply") {
			t.Errorf("the skill names %q; agents have no approve or apply tool", n)
		}
	}
}
