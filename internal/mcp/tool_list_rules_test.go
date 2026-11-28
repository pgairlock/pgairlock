package mcp

import (
	"strings"
	"testing"
)

func TestListRulesReturnsRegistryWithDocs(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "list_rules", nil)
	if !e.OK || !strings.Contains(string(e.Data), `"id":"PGA001"`) || !strings.Contains(string(e.Data), "help_uri") {
		t.Fatalf("got %+v %s", e, e.Data)
	}
	if !strings.Contains(e.NextAction, "lint_migration") || len(fb.calls) != 1 {
		t.Errorf("next_action=%q calls=%v", e.NextAction, fb.calls)
	}
}
