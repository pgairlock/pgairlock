package proof

import (
	"slices"
	"strings"
	"testing"
)

// lockedTwoTables: an ADD FOREIGN KEY takes SHARE ROW EXCLUSIVE on the
// referencing and the referenced table (both subjects). Only the referencing
// table has a write-stall invariant and probe series; the statement's
// requires leave the stall kind out, so no requirement coverage catches it.
func lockedTwoTables() Proof {
	p := greenProof()
	p.Change.Statements = []Statement{{
		File: "V2__idx.sql", N: 1, SQL: "ALTER TABLE public.t ADD CONSTRAINT f FOREIGN KEY (a) REFERENCES public.parent (id)",
		Lock: "SHARE ROW EXCLUSIVE", Operation: "add_fk", Subjects: []string{"public.t", "public.parent"},
		Requires: []string{"ATK-003"},
	}}
	return p
}

func TestEvaluate_LockedTableWithoutProbesIsUnobserved(t *testing.T) {
	v, reasons := Evaluate(lockedTwoTables())
	if v != VerdictAmber {
		t.Fatalf("verdict %s, want amber (reasons %q)", v, reasons)
	}
	if !slices.ContainsFunc(reasons, func(r string) bool {
		return strings.Contains(r, "unobserved") && strings.Contains(r, "public.parent") && strings.Contains(r, "write_stall_budget")
	}) {
		t.Fatalf("no unobserved reason naming public.parent: %q", reasons)
	}
	for _, r := range reasons {
		if strings.Contains(r, "public.t ") || strings.HasSuffix(r, "public.t") {
			t.Errorf("the probed table must not be reported: %q", r)
		}
	}
}

func TestEvaluate_LockedTableNeedsProbeSeries(t *testing.T) {
	// The invariant is declared required and held, but no probe series of
	// the table exists: still unobserved.
	p := lockedTwoTables()
	p.Invariants = append(p.Invariants, Invariant{ID: "write_stall_budget.public.parent", Required: true, BudgetMS: i64(200), Status: StatusHeld, Evidence: []string{"O-1"}})
	v, reasons := Evaluate(p)
	if v != VerdictAmber || !slices.ContainsFunc(reasons, func(r string) bool {
		return strings.Contains(r, "public.parent") && strings.Contains(r, "no write probe series")
	}) {
		t.Fatalf("verdict %s reasons %q, want amber with a missing write probe series for public.parent", v, reasons)
	}

	// With a measured series and a required invariant for both tables it is green.
	p.Observations = append(p.Observations, Observation{ID: "O-3", Type: "probe_stall_ms", Probe: ProbeWrite, Subject: "public.parent", Value: num(30),
		ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00.002Z", SHA: sha('4')})
	p.Trials[0].ObservationIDs = append(p.Trials[0].ObservationIDs, "O-3")
	p.Invariants[1].Evidence = []string{"O-3"}
	if v, reasons := Evaluate(p); v != VerdictGreen {
		t.Fatalf("verdict %s, want green (reasons %q)", v, reasons)
	}
}

func TestEvaluate_AccessExclusiveNeedsReadAndWriteSeries(t *testing.T) {
	p := greenProof()
	p.Change.Statements[0].Lock = "ACCESS EXCLUSIVE"
	p.Change.Statements[0].Operation = "drop_index"
	v, reasons := Evaluate(p)
	if v != VerdictAmber || !slices.ContainsFunc(reasons, func(r string) bool {
		return strings.Contains(r, "read_stall_budget.public.t") && strings.Contains(r, "unobserved")
	}) {
		t.Fatalf("verdict %s reasons %q, want amber naming read_stall_budget.public.t", v, reasons)
	}
	for _, r := range reasons {
		if strings.Contains(r, "write_stall_budget.public.t") {
			t.Errorf("the write side is observed: %q", r)
		}
	}
}

func TestEvaluate_NonBlockingLockNeedsNoSeries(t *testing.T) {
	for lock, op := range map[string]string{"SHARE UPDATE EXCLUSIVE": "create_index_concurrently", "NONE": "set"} {
		p := lockedTwoTables()
		p.Change.Statements[0].Lock = lock
		p.Change.Statements[0].Operation = op
		if v, reasons := Evaluate(p); v != VerdictGreen {
			t.Errorf("lock %s: verdict %s, want green (reasons %q)", lock, v, reasons)
		}
	}
}
