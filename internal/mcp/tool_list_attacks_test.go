package mcp

import (
	"strings"
	"testing"
)

func TestListAttacksReturnsCatalogWithInvariants(t *testing.T) {
	cs := connect(t, &fakeBackend{}, testPrincipal)
	e, _ := callTool(t, cs, "list_attacks", nil)
	if !e.OK || !strings.Contains(string(e.Data), `"id":"ATK-005b"`) || !strings.Contains(string(e.Data), `"invariant":"write_stall_budget"`) {
		t.Fatalf("got %+v %s", e, e.Data)
	}
	if !strings.Contains(e.NextAction, "rehearse_change") {
		t.Errorf("next_action=%q", e.NextAction)
	}
}
