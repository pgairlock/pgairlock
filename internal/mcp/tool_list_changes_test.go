package mcp

import (
	"strings"
	"testing"
)

func TestListChangesFiltersByStatus(t *testing.T) {
	fb := &fakeBackend{changes: []ChangeSummary{{ID: "CR-1", Title: "idx", Status: "rehearsed_red", Verdict: "red"}}}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "list_changes", map[string]any{"status": "rehearsed_red"})
	if !e.OK || !strings.Contains(string(e.Data), "CR-1") || fb.lastIn != "rehearsed_red" {
		t.Fatalf("got %+v %s (backend status %v)", e, e.Data, fb.lastIn)
	}
}

func TestListChangesEmptyIsEmptyList(t *testing.T) {
	cs := connect(t, &fakeBackend{}, testPrincipal)
	e, _ := callTool(t, cs, "list_changes", nil)
	if !e.OK || string(e.Data) != `{"changes":[]}` {
		t.Errorf("want empty list, got %s", e.Data)
	}
}

func TestListChangesRejectsUnknownStatus(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "list_changes", map[string]any{"status": "pending_approval"})
	wantCode(t, e, "invalid_input")
	if len(fb.calls) != 0 {
		t.Errorf("backend called")
	}
}
