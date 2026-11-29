package mcp

import (
	"strings"
	"testing"
)

func TestLintMigrationReturnsFindingsWithRecovery(t *testing.T) {
	fb := &fakeBackend{lint: LintResult{Findings: []LintFinding{{RuleID: "PGA001", Severity: "error", Line: 1,
		Message: "CREATE INDEX without CONCURRENTLY", SafeAlternative: "CREATE INDEX CONCURRENTLY in a -- pgairlock:no-transaction file"}}}}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "lint_migration", map[string]any{"filename": "V2__idx.sql", "sql": "CREATE INDEX i ON t (a);"})
	if !e.OK || !strings.Contains(string(e.Data), "PGA001") {
		t.Fatalf("want findings, got %+v", e)
	}
	if len(e.Recovery) != 1 || !strings.Contains(e.Recovery[0], "CONCURRENTLY") || e.NextAction == "" {
		t.Errorf("findings must come with recovery and next_action: %+v", e)
	}
	if fb.principal != *testPrincipal {
		t.Errorf("backend got principal %+v", fb.principal)
	}
}

func TestLintMigrationCleanFilePointsToPropose(t *testing.T) {
	cs := connect(t, &fakeBackend{}, testPrincipal)
	e, _ := callTool(t, cs, "lint_migration", map[string]any{"filename": "V2__idx.sql", "sql": "select 1"})
	if !e.OK || !strings.Contains(e.NextAction, "propose_change") || !strings.Contains(string(e.Data), `"findings":[]`) {
		t.Errorf("clean lint: %+v data=%s", e, e.Data)
	}
}

func TestLintMigrationRejectsInvalidInput(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "lint_migration", map[string]any{"filename": "V2.sql", "sql": ""})
	wantCode(t, e, "invalid_input")
	e, _ = callTool(t, cs, "lint_migration", map[string]any{"filename": "V2.sql", "sql": strings.Repeat("x", maxSQLBytes+1)})
	wantCode(t, e, "invalid_input")
	if len(fb.calls) != 0 {
		t.Errorf("backend called with invalid input")
	}
}
