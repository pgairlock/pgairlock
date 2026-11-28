package main

import (
	"strings"
	"testing"
)

func expectOf(t *testing.T, id string) *Expect {
	t.Helper()
	for _, s := range scenarios {
		if s.ID == id {
			e := s.Expect
			return &e
		}
	}
	t.Fatalf("no scenario %s", id)
	return nil
}

func hasIssue(rr RunResult, sub string) bool {
	for _, i := range rr.Issues {
		if strings.Contains(i, sub) {
			return true
		}
	}
	return false
}

func TestValidateUnexpectedDDLError(t *testing.T) {
	for _, id := range []string{"S1", "S2", "S5a"} {
		rr := RunResult{Scenario: id, Probes: fullProbes(2),
			Steps: []Step{{SQL: "x", SQLState: "42P07", Error: "ERROR: relation already exists (SQLSTATE 42P07)"}}}
		validate(&rr, expectOf(t, id), expectedProbes(), 10)
		if rr.Complete || !hasIssue(rr, "42P07") {
			t.Errorf("%s: an unexpected DDL error must make the run incomplete, issues=%v", id, rr.Issues)
		}
	}
}

func TestValidateMissingStep(t *testing.T) {
	rr := RunResult{Scenario: "S5b", Probes: fullProbes(2), Steps: []Step{{SQL: "ADD … NOT VALID"}}}
	validate(&rr, expectOf(t, "S5b"), expectedProbes(), 10)
	if rr.Complete || !hasIssue(rr, "steps") {
		t.Fatalf("missing VALIDATE step not flagged: %v", rr.Issues)
	}
}

func s4Steps(state string) []Step {
	last := Step{SQL: "ALTER TABLE …"}
	if state != "" {
		last.SQLState, last.Error = state, "ERROR (SQLSTATE "+state+")"
	}
	return []Step{{SQL: convoyPreamble}, last}
}

func TestValidateAbsentLockWait(t *testing.T) {
	for _, sync := range []*Sync{nil, {LockWaitObserved: false}} {
		rr := RunResult{Scenario: "S4", Probes: fullProbes(2), Steps: s4Steps("55P03"), Sync: sync}
		validate(&rr, expectOf(t, "S4"), expectedProbes(), 10)
		if rr.Complete || !hasIssue(rr, "lock wait") {
			t.Fatalf("absent lock wait not flagged (sync=%+v): %v", sync, rr.Issues)
		}
	}
	rr := RunResult{Scenario: "S3", Probes: fullProbes(2), Steps: []Step{{SQL: "ALTER TABLE …"}}}
	validate(&rr, expectOf(t, "S3"), expectedProbes(), 10)
	if rr.Complete {
		t.Fatal("S3 without an observed lock wait must be incomplete")
	}
}

func TestValidateS4RequiresLockTimeoutFailure(t *testing.T) {
	ok := &Sync{LockWaitObserved: true}
	for _, state := range []string{"", "57014"} {
		rr := RunResult{Scenario: "S4", Probes: fullProbes(2), Steps: s4Steps(state), Sync: ok}
		validate(&rr, expectOf(t, "S4"), expectedProbes(), 10)
		if rr.Complete || !hasIssue(rr, "55P03") {
			t.Errorf("S4 ending in %q must be incomplete (want 55P03): %v", state, rr.Issues)
		}
	}
	rr := RunResult{Scenario: "S4", Probes: fullProbes(2), Steps: s4Steps("55P03"), Sync: ok}
	validate(&rr, expectOf(t, "S4"), expectedProbes(), 10)
	if !rr.Complete {
		t.Fatalf("valid S4 run flagged: %v", rr.Issues)
	}
}

func TestValidateFailedPreambleIsIncomplete(t *testing.T) {
	steps := s4Steps("55P03")
	steps[0].SQLState, steps[0].Error = "42601", "syntax error"
	rr := RunResult{Scenario: "S4", Probes: fullProbes(2), Steps: steps, Sync: &Sync{LockWaitObserved: true}}
	validate(&rr, expectOf(t, "S4"), expectedProbes(), 10)
	if rr.Complete {
		t.Fatal("a failed intermediate step must make the run incomplete")
	}
}
