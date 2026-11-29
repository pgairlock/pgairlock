package mcp

import (
	"strings"
	"testing"
)

func TestRehearseChangePointsToGetProof(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "rehearse_change", map[string]any{"change_id": "CR-7"})
	if !e.OK || !strings.Contains(string(e.Data), `"verdict":"red"`) {
		t.Fatalf("got %+v %s", e, e.Data)
	}
	if !strings.Contains(e.NextAction, "get_proof") || fb.lastIn != "CR-7" {
		t.Errorf("next_action=%q backend id=%v", e.NextAction, fb.lastIn)
	}
}

func TestRehearseChangeRejectsMalformedID(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	for _, id := range []string{"", "7", "CR-0", "CR-7; DROP TABLE x", "../CR-7"} {
		e, _ := callTool(t, cs, "rehearse_change", map[string]any{"change_id": id})
		wantCode(t, e, "invalid_input")
	}
	if len(fb.calls) != 0 {
		t.Errorf("backend called with malformed ids")
	}
}

func TestRehearseChangeForeignChangeIsNotFound(t *testing.T) {
	cs := connect(t, &fakeBackend{err: &Error{Code: "not_found", Message: "change request not found"}}, testPrincipal)
	e, _ := callTool(t, cs, "rehearse_change", map[string]any{"change_id": "CR-99"})
	if e.OK || e.Error.Code != "not_found" {
		t.Errorf("want not_found, got %+v", e)
	}
}

func TestRehearseChangeRunLimitCarriesNextAction(t *testing.T) {
	cs := connect(t, &fakeBackend{err: &Error{Code: "run_concurrency_limit", Message: "run limit",
		NextAction: "Wait for the running rehearsal to finish, then call rehearse_change again."}}, testPrincipal)
	e, _ := callTool(t, cs, "rehearse_change", map[string]any{"change_id": "CR-7"})
	wantCode(t, e, "run_concurrency_limit")
	if !strings.Contains(e.NextAction, "rehearse_change again") {
		t.Errorf("next_action=%q", e.NextAction)
	}
}
