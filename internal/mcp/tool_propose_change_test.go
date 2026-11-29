package mcp

import (
	"strings"
	"testing"
)

func TestProposeChangeCreatesDraftAndPointsToRehearse(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "propose_change", map[string]any{"title": "Index orders.customer_id", "files": []map[string]any{
		{"name": "V2__idx.sql", "role": "forward", "sql": "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON orders (customer_id);"},
		{"name": "U2__idx.sql", "role": "undo", "sql": "DROP INDEX CONCURRENTLY i;"},
	}})
	if !e.OK || !strings.Contains(string(e.Data), `"status":"draft"`) {
		t.Fatalf("want draft change, got %+v %s", e, e.Data)
	}
	if !strings.Contains(e.NextAction, "rehearse_change") || !strings.Contains(e.NextAction, "CR-7") {
		t.Errorf("next_action = %q", e.NextAction)
	}
	in := fb.lastIn.(ProposeInput)
	if len(in.Files) != 2 || fb.principal.Project != "orders-service" {
		t.Errorf("backend got %+v as %+v", in, fb.principal)
	}
}

func TestProposeChangeRejectsInvalidFiles(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	for name, files := range map[string][]map[string]any{
		"no files":   {},
		"bad role":   {{"name": "V2.sql", "role": "apply", "sql": "select 1"}},
		"no forward": {{"name": "U2.sql", "role": "undo", "sql": "select 1"}},
		"empty sql":  {{"name": "V2.sql", "role": "forward", "sql": ""}},
	} {
		e, _ := callTool(t, cs, "propose_change", map[string]any{"title": "x", "files": files})
		if e.OK || e.Error == nil || e.Error.Code != "invalid_input" {
			t.Errorf("%s: want invalid_input, got %+v", name, e)
		}
	}
	if len(fb.calls) != 0 {
		t.Errorf("backend called with invalid input: %v", fb.calls)
	}
}

func TestProposeChangePassesPolicyRefusal(t *testing.T) {
	fb := &fakeBackend{err: &Error{Code: "policy_refused", Message: "run limit reached for this token", Recovery: []string{"wait for running rehearsals"}}}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "propose_change", map[string]any{"title": "x", "files": []map[string]any{{"name": "V2.sql", "role": "forward", "sql": "select 1"}}})
	wantCode(t, e, "policy_refused")
}
