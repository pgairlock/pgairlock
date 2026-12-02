package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func num(s string) *proof.Number { n := proof.Number(s); return &n }

// redProof is an incident proof whose ATK-005b broke on a proven write lock
// wait of lowerMS on table, cited by the attack.
func redProof(table string, probe proof.Probe, lowerMS string) proof.Proof {
	return proof.Proof{
		Evaluation: proof.EvalLockWaitV1, Verdict: proof.VerdictRed,
		Observations: []proof.Observation{
			{ID: "O-1", Type: proof.ObsProbeLockWait, Probe: probe, Subject: table, Value: num(lowerMS), LowerBoundMS: num(lowerMS), UpperBoundMS: num("900")},
			{ID: "O-2", Type: proof.ObsMigrationSQLState, Subject: "00000", Value: num("2")},
		},
		Invariants: []proof.Invariant{{ID: "write_stall_budget." + table, Status: proof.StatusBroken, Evidence: []string{"O-1"}}},
		Attacks: []proof.Attack{{ID: "ATK-005b", Status: proof.AttackBroke, Invariant: "write_stall_budget." + table, Evidence: []string{"O-1"},
			Report: "Tried writes during the index build"}},
	}
}

func greenProof() proof.Proof {
	return proof.Proof{Evaluation: proof.EvalLockWaitV1, Verdict: proof.VerdictGreen,
		Attacks: []proof.Attack{{ID: "ATK-005b", Status: proof.AttackHeld, Invariant: "write_stall_budget.public.events"}}}
}

// fake returns incident proofs from incident (one per run, the last repeated) and green for fixed.
func fake(incident ...proof.Proof) (Rehearser, *[]Run) {
	var runs []Run
	return func(_ context.Context, r Run) (proof.Proof, error) {
		runs = append(runs, r)
		if r.Variant == VarFixed {
			return greenProof(), nil
		}
		return incident[min(r.N, len(incident))-1], nil
	}, &runs
}

func loadDemo(t *testing.T, yaml string) *Case {
	t.Helper()
	c, err := LoadCase(writeCase(t, yaml, baseFiles...))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func joined(errs []error) string { return errors.Join(errs...).Error() }

// A case whose expectations hold passes, and a timing case rehearses the
// incident three times (pass^3) and the fix once, with the case's inputs.
func TestGallery_CaughtIncidentPasses(t *testing.T) {
	c := loadDemo(t, validCaseYAML)
	reh, runs := fake(redProof("public.events", proof.ProbeWrite, "450"))
	if errs := Check(context.Background(), c, reh, nil); len(errs) > 0 {
		t.Fatalf("unexpected failures:\n%s", joined(errs))
	}
	if len(*runs) != 4 {
		t.Fatalf("%d rehearsals, want 3 incident + 1 fixed", len(*runs))
	}
	r := (*runs)[0]
	if r.Template != "gallery_demo" || r.BudgetMS != 200 || r.Forward.Name != "V1__incident.sql" || !strings.Contains(r.Forward.SQL, "CREATE INDEX") || r.Undo != nil {
		t.Fatalf("run inputs %+v", r)
	}
}

// G-AC1 (RED first): an expected break that holds fails the case, naming it and the attack.
func TestGallery_ExpectedBreakThatHoldsFails(t *testing.T) {
	c := loadDemo(t, validCaseYAML)
	held := redProof("public.events", proof.ProbeWrite, "450")
	held.Attacks[0].Status = proof.AttackHeld
	reh, _ := fake(held)
	errs := Check(context.Background(), c, reh, nil)
	if len(errs) == 0 {
		t.Fatal("a case whose expected break holds passed")
	}
	if msg := joined(errs); !strings.Contains(msg, "demo-2025-01-02") || !strings.Contains(msg, "ATK-005b") || !strings.Contains(msg, "want broke") {
		t.Fatalf("failure does not name the case and the attack:\n%s", msg)
	}
}

// G-AC1: a lint rule the case expects that is no longer reported fails the case.
func TestGallery_MissingLintRuleFails(t *testing.T) {
	c := loadDemo(t, strings.Replace(validCaseYAML, "lint: [PGA001]", "lint: [PGA001, PGA008]", 1))
	reh, _ := fake(redProof("public.events", proof.ProbeWrite, "450"))
	if msg := joined(Check(context.Background(), c, reh, nil)); !strings.Contains(msg, "lint rule PGA008 is no longer reported") {
		t.Fatalf("missing lint rule not reported:\n%s", msg)
	}
}

// G-AC2: a fixed variant that rehearses non-green fails the case.
func TestGallery_FixedNotGreenFails(t *testing.T) {
	c := loadDemo(t, validCaseYAML)
	reh := func(_ context.Context, r Run) (proof.Proof, error) {
		if r.Variant == VarFixed {
			p := greenProof()
			p.Verdict = proof.VerdictAmber
			return p, nil
		}
		return redProof("public.events", proof.ProbeWrite, "450"), nil
	}
	if msg := joined(Check(context.Background(), c, reh, nil)); !strings.Contains(msg, "fixed (V2__fixed.sql)") || !strings.Contains(msg, "verdict amber, want green") {
		t.Fatalf("non-green fix not reported:\n%s", msg)
	}
}

// pass^3: one of three incident runs that misses the margin fails the case.
func TestGallery_TimingCaseNeedsEveryRun(t *testing.T) {
	c := loadDemo(t, validCaseYAML)
	ok := redProof("public.events", proof.ProbeWrite, "450")
	reh, _ := fake(ok, ok, redProof("public.events", proof.ProbeWrite, "250"))
	if msg := joined(Check(context.Background(), c, reh, nil)); !strings.Contains(msg, "run 3/3") {
		t.Fatalf("a failing third run was not reported:\n%s", msg)
	}
}

// G-AC3c: the expected attack broke, but for a reason unrelated to the incident.
func TestGalleryEvidence_UnrelatedBreak(t *testing.T) {
	sqlCase := strings.Replace(validCaseYAML, "evidence: {kind: write_stall, table: public.events, min_margin: 2.0}", "evidence: {kind: sqlstate, sqlstate: 55P03}", 1)
	totalLatency := redProof("public.events", proof.ProbeWrite, "450")
	totalLatency.Evaluation = ""
	uncited := redProof("public.events", proof.ProbeWrite, "450")
	uncited.Attacks[0].Evidence, uncited.Invariants[0].Evidence = nil, nil
	for _, tc := range []struct {
		name string
		yaml string
		p    proof.Proof
		want string
	}{
		{"other table", validCaseYAML, redProof("public.accounts", proof.ProbeWrite, "450"), "no cited write lock wait on public.events"},
		{"read stall, not write", validCaseYAML, redProof("public.events", proof.ProbeRead, "450"), "no cited write lock wait on public.events"},
		{"margin below min_margin", validCaseYAML, redProof("public.events", proof.ProbeWrite, "399"), "below min_margin 2.00 × budget 200 ms = 400.0 ms"},
		{"lock wait not cited", validCaseYAML, uncited, "no cited write lock wait"},
		{"total-latency proof", validCaseYAML, totalLatency, "want lock_wait/v1"},
		{"other SQLSTATE", sqlCase, redProof("public.events", proof.ProbeWrite, "450"), "no SQLSTATE 55P03"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reh, _ := fake(tc.p)
			errs := Check(context.Background(), loadDemo(t, tc.yaml), reh, nil)
			if len(errs) == 0 {
				t.Fatal("an unrelated break satisfied the case")
			}
			if msg := joined(errs); !strings.Contains(msg, tc.want) {
				t.Fatalf("failure does not say %q:\n%s", tc.want, msg)
			}
		})
	}
}

// SQLSTATE evidence is met by the migration's final SQLSTATE, an attack
// observation error, or (with a query) the ATK-001 report.
func TestGalleryEvidence_SQLState(t *testing.T) {
	yaml := strings.Replace(validCaseYAML, "evidence: {kind: write_stall, table: public.events, min_margin: 2.0}", "evidence: {kind: sqlstate, sqlstate: '42703'}", 1)
	p := redProof("public.events", proof.ProbeWrite, "450")
	p.Observations[1].Subject = "42703"
	reh, runs := fake(p)
	if errs := Check(context.Background(), loadDemo(t, yaml), reh, nil); len(errs) > 0 {
		t.Fatalf("migration SQLSTATE not accepted:\n%s", joined(errs))
	}
	if len(*runs) != 2 {
		t.Fatalf("%d rehearsals, want 1 incident + 1 fixed (no timing expectation)", len(*runs))
	}
	yaml = strings.Replace(yaml, "sqlstate: '42703'}", "sqlstate: '42703', query: q001}", 1)
	p = redProof("public.events", proof.ProbeWrite, "450")
	p.Attacks[0].Report = "Tried 1 previous-version queries, expected 0 errors, got q001: 42703 column does not exist."
	reh, _ = fake(p)
	if errs := Check(context.Background(), loadDemo(t, yaml), reh, nil); len(errs) > 0 {
		t.Fatalf("query SQLSTATE not accepted:\n%s", joined(errs))
	}
	p.Attacks[0].Report = "got q002: 42703 column does not exist."
	reh, _ = fake(p)
	if errs := Check(context.Background(), loadDemo(t, yaml), reh, nil); len(errs) == 0 {
		t.Fatal("another query's SQLSTATE satisfied the case")
	}
}

// G-AC4: a page-only case is never rehearsed.
func TestGallery_NotReproducibleSkipped(t *testing.T) {
	dir := writeCase(t, `id: demo-2025-01-02
title: Needs a replica
source: {url: https://example.com/postmortem, published: 2025-01-02, checked: 2026-12-01}
summary: According to the report, a replica fell behind.
why_not: needs a streaming replica
files: [case.yaml]
reproducible: false
`)
	c, err := LoadCase(dir)
	if err != nil {
		t.Fatal(err)
	}
	reh, runs := fake()
	if errs := Check(context.Background(), c, reh, nil); len(errs) > 0 || len(*runs) > 0 {
		t.Fatalf("page-only case rehearsed: %d runs, %v", len(*runs), errs)
	}
}

// Review of #293: a migration that indexes several tables yields one ATK-005b
// per table; the expectation is met by whichever instance broke with the
// required evidence, not only by the first.
func TestGalleryEvidence_SeveralInstancesOfAnAttack(t *testing.T) {
	p := redProof("public.events", proof.ProbeWrite, "450")
	other := redProof("public.accounts", proof.ProbeWrite, "450")
	o := other.Observations[0]
	o.ID = "O-9"
	p.Observations = append(p.Observations, o)
	a := other.Attacks[0]
	a.Evidence = []string{"O-9"}
	inv := other.Invariants[0]
	inv.Evidence = []string{"O-9"}
	p.Attacks = append([]proof.Attack{a}, p.Attacks...) // the other table's instance comes first
	p.Invariants = append(p.Invariants, inv)
	reh, _ := fake(p)
	if errs := Check(context.Background(), loadDemo(t, validCaseYAML), reh, nil); len(errs) > 0 {
		t.Fatalf("the later instance on public.events was not accepted:\n%s", joined(errs))
	}
}
