package proof

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// Regression tests for the third review round of PR #41.

// patchProof marshals p, replaces old with new exactly once and decodes the
// result, so tests can set values and fields as a JSON document would.
func patchProof(t *testing.T, p Proof, pairs ...string) Proof {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for i := 0; i+1 < len(pairs); i += 2 {
		if strings.Count(s, pairs[i]) != 1 {
			t.Fatalf("fixture must contain %q exactly once: %s", pairs[i], s)
		}
		s = strings.Replace(s, pairs[i], pairs[i+1], 1)
	}
	var back Proof
	if err := json.Unmarshal([]byte(s), &back); err != nil {
		t.Fatal(err)
	}
	return back
}

func wantVerdict(t *testing.T, p Proof, want Verdict) {
	t.Helper()
	if got, reasons := Evaluate(p); got != want {
		t.Fatalf("verdict = %s, want %s (reasons: %v)", got, want, reasons)
	}
}

// Finding 1: negative or non-finite values must never satisfy a predicate.
func TestVerdictRejectsNegativeAndNonFiniteValues(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"no_invalid_index count -1", func(p *Proof) {
			p.Observations[1].Value = num(-1)
			withInvariant("no_invalid_index.public.t", []string{"O-2"})(p)
		}, VerdictAmber},
		{"old_app_queries_ok errors -1", withInvariant("old_app_queries_ok.public.t", []string{"O-3"},
			obsAt("O-3", "old_app_query_errors", "public.t", -1)), VerdictAmber},
		{"rows_preserved -1 before and after", withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"},
			obsAt("O-3", "row_count_before", "public.t", -1), obsAt("O-4", "row_count_after", "public.t", -1)), VerdictAmber},
		{"stall -1 ms", func(p *Proof) { p.Observations[0].Value = num(-1) }, VerdictAmber},
		{"stall NaN", func(p *Proof) { p.Observations[0].Value = num(math.NaN()) }, VerdictAmber},
		{"stall +Inf", func(p *Proof) { p.Observations[0].Value = num(math.Inf(1)) }, VerdictAmber},
		{"invalid index count NaN", func(p *Proof) {
			p.Observations[1].Value = num(math.NaN())
			withInvariant("no_invalid_index.public.t", []string{"O-2"})(p)
		}, VerdictAmber},
	})
}

// Finding 2: budget_ms never replaces a non-budget kind's predicate.
func TestVerdictDispatchesByKindNotBudget(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"no_invalid_index with budget_ms and an in-budget _ms sample", func(p *Proof) {
			p.Observations[1].Value = num(1)
			p.Invariants = append(p.Invariants, Invariant{ID: "no_invalid_index.public.t", Required: true,
				BudgetMS: i64(200), Status: StatusHeld, Evidence: []string{"O-1", "O-2"}})
		}, VerdictRed},
		{"unlisted stall budget kind is unverified", func(p *Proof) {
			p.Invariants = append(p.Invariants, Invariant{ID: "lock_stall_budget.public.t", Required: true,
				BudgetMS: i64(200), Status: StatusHeld, Evidence: []string{"O-1"}})
		}, VerdictAmber},
	})
}

// Finding 3: a held attack's evidence must satisfy the invariant it names.
func TestVerdictHeldAttackEvaluatesItsInvariant(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"contradictory evidence invalid_indexes=1", func(p *Proof) { p.Observations[1].Value = num(1) }, VerdictRed},
		{"unrelated evidence type", func(p *Proof) { p.Attacks[0].Evidence = []string{"O-1"} }, VerdictAmber},
		{"evidence for another subject", func(p *Proof) {
			p.Observations = append(p.Observations, obsAt("O-3", "invalid_indexes_after_repair", "public.u", 0))
			p.Attacks[0].Evidence = []string{"O-3"}
		}, VerdictAmber},
		{"declared budget applies to attack evidence", func(p *Proof) {
			stall := obsAt("O-3", "probe_stall_ms", "public.t", 500)
			stall.Probe = ProbeWrite
			p.Observations = append(p.Observations, stall)
			p.Attacks[0].Invariant = "write_stall_budget.public.t"
			p.Attacks[0].Evidence = []string{"O-3"}
		}, VerdictRed},
		{"negative attack evidence", func(p *Proof) { p.Observations[1].Value = num(-1) }, VerdictAmber},
	})
}

const twoP53 = "9007199254740992" // 2^53

// Finding 4: observation values are lossless.
func TestObservationValuesAreLossless(t *testing.T) {
	rows := func(before, after string) Proof {
		p := greenProof()
		withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"},
			obsAt("O-3", "row_count_before", "public.t", 1), obsAt("O-4", "row_count_after", "public.t", 2))(&p)
		return patchProof(t, p, `"value":1,`, `"value":`+before+`,`, `"value":2,`, `"value":`+after+`,`)
	}
	t.Run("2^53+1 before vs 2^53 after is red", func(t *testing.T) {
		wantVerdict(t, rows(above2p53, twoP53), VerdictRed)
	})
	t.Run("equal large counts stay green", func(t *testing.T) {
		wantVerdict(t, rows(above2p53, above2p53), VerdictGreen)
	})
	t.Run("distinct large values give distinct digests", func(t *testing.T) {
		d1, err := Digest(rows(above2p53, above2p53))
		if err != nil {
			t.Fatal(err)
		}
		d2, err := Digest(rows(twoP53, above2p53))
		if err != nil {
			t.Fatal(err)
		}
		if d1 == d2 {
			t.Fatal("2^53 and 2^53+1 give the same proof digest")
		}
	})
	t.Run("round trip keeps the literal", func(t *testing.T) {
		b, err := json.Marshal(rows(above2p53, twoP53))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"value":`+above2p53+`,`) {
			t.Fatalf("large observation value lost: %s", b)
		}
	})
	t.Run("value must be a JSON number", func(t *testing.T) {
		b, _ := json.Marshal(greenProof())
		bad := strings.Replace(string(b), `"value":40,`, `"value":"40",`, 1)
		var p Proof
		if err := json.Unmarshal([]byte(bad), &p); err == nil {
			t.Fatal("a quoted value decoded as a number")
		}
	})
}

// Finding 5: a lower bound that already proves inequality is red.
func TestVerdictRowsPreservedLowerBounds(t *testing.T) {
	lb := func(o Observation) Observation { o.LowerBound = true; return o }
	before := func(v float64) Observation { return obsAt("O-3", "row_count_before", "public.t", v) }
	after := func(v float64) Observation { return obsAt("O-4", "row_count_after", "public.t", v) }
	ids := []string{"O-3", "O-4"}
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"before >=1000, after 999", withInvariant("rows_preserved.public.t", ids, lb(before(1000)), after(999)), VerdictRed},
		{"before 1000, after >=1001", withInvariant("rows_preserved.public.t", ids, before(1000), lb(after(1001))), VerdictRed},
		{"before 999, after >=1000", withInvariant("rows_preserved.public.t", ids, before(999), lb(after(1000))), VerdictRed},
		{"before >=1000, after 1000 overlaps", withInvariant("rows_preserved.public.t", ids, lb(before(1000)), after(1000)), VerdictAmber},
		{"before >=999, after 1000 overlaps", withInvariant("rows_preserved.public.t", ids, lb(before(999)), after(1000)), VerdictAmber},
		{"both lower bounds overlap", withInvariant("rows_preserved.public.t", ids, lb(before(1000)), lb(after(5))), VerdictAmber},
	})
}

// Finding 8: a statement names its file; CREATE INDEX CONCURRENTLY cannot run
// inside a transactional file.
func TestVerdictStatementFile(t *testing.T) {
	stmt := `"n":1,`
	t.Run("concurrent index in transactional file is red", func(t *testing.T) {
		p := greenProof()
		p.Change.Files[0].Transactional = true
		wantVerdict(t, patchProof(t, p, stmt, `"file":"V2__idx.sql","n":1,`), VerdictRed)
	})
	t.Run("statement names an unknown file", func(t *testing.T) {
		wantVerdict(t, patchProof(t, greenProof(), stmt, `"file":"V9__nope.sql","n":1,`), VerdictAmber)
	})
	t.Run("statement names no file", func(t *testing.T) {
		wantVerdict(t, patchProof(t, greenProof(), `"file":"V2__idx.sql",`, ``), VerdictAmber)
	})
	t.Run("concurrent index in non-transactional file stays green", func(t *testing.T) {
		wantVerdict(t, greenProof(), VerdictGreen)
	})
}
