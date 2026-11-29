package mcp

import (
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

func proofBackend(t *testing.T) *fakeBackend {
	return &fakeBackend{proofs: map[string]proof.Proof{
		"CR-1": loadProof(t, "red"), "CR-2": loadProof(t, "amber"), "CR-3": loadProof(t, "green"),
	}}
}

func TestGetProofRedCarriesReasonsAsRecovery(t *testing.T) {
	cs := connect(t, proofBackend(t), testPrincipal)
	e, _ := callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-1"})
	if !e.OK || !strings.Contains(string(e.Data), `"verdict":"red"`) || !strings.Contains(string(e.Data), `"proof_digest"`) {
		t.Fatalf("got %+v %s", e, e.Data)
	}
	joined := strings.Join(e.Recovery, "\n")
	if !strings.Contains(joined, "write stall 1,580 ms vs budget 200 ms (O-7)") || !strings.Contains(joined, "ATK-005b broke") {
		t.Errorf("recovery must name measured value vs budget and the broken attack: %q", joined)
	}
	if !strings.Contains(e.NextAction, "propose_change") || len(e.Hints) == 0 || e.Hints[0] != proof.Label {
		t.Errorf("next_action=%q hints=%v", e.NextAction, e.Hints)
	}
}

func TestGetProofGreenSaysAgentCannotApprove(t *testing.T) {
	cs := connect(t, proofBackend(t), testPrincipal)
	e, _ := callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-3"})
	if !e.OK || !strings.Contains(e.NextAction, "Agents cannot approve") || len(e.Recovery) != 0 {
		t.Errorf("green: %+v", e)
	}
}

func TestGetProofMarkdownUsesRenderer(t *testing.T) {
	cs := connect(t, proofBackend(t), testPrincipal)
	e, _ := callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-2", "format": "markdown"})
	if !e.OK || !strings.Contains(string(e.Data), "pgairlock-proof") || strings.Contains(string(e.Data), `"proof":`) {
		t.Errorf("markdown format: %s", e.Data)
	}
	_ = render.Marker
}

func TestGetProofRejectsBadInputAndMissingChange(t *testing.T) {
	cs := connect(t, proofBackend(t), testPrincipal)
	e, _ := callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-1", "format": "html"})
	wantCode(t, e, "invalid_input")
	e, _ = callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-404"})
	if e.OK || e.Error.Code != "not_found" {
		t.Errorf("want not_found, got %+v", e)
	}
}
