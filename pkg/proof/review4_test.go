package proof

import (
	"encoding/json"
	"testing"
)

// Regression tests for the fourth review round of PR #41.

func lit(s string) *Number { n := Number(s); return &n }

// Finding 1: repeated change.files[].name is ambiguous.
func TestVerdictDuplicateFileNames(t *testing.T) {
	file := func(tx bool) ChangeFile { return ChangeFile{Name: "V2__idx.sql", Transactional: tx, SHA: sha('2')} }
	for name, files := range map[string][]ChangeFile{
		"transactional first": {file(true), file(false)},
		"transactional last":  {file(false), file(true)},
	} {
		t.Run("concurrent index, "+name, func(t *testing.T) {
			p := greenProof()
			p.Change.Files = files
			wantVerdict(t, p, VerdictRed)
		})
	}
	t.Run("both non-transactional is ambiguous", func(t *testing.T) {
		p := greenProof()
		p.Change.Files = []ChangeFile{file(false), file(false)}
		wantVerdict(t, p, VerdictAmber)
	})
}

// Finding 2: repeated invariant ids are ambiguous; an attack must not borrow
// a budget from an ambiguous id.
func TestVerdictDuplicateInvariantIDs(t *testing.T) {
	inv := func(budget int64) Invariant {
		return Invariant{ID: "write_stall_budget.public.t", Required: true, BudgetMS: i64(budget),
			Status: StatusHeld, Evidence: []string{"O-1"}}
	}
	for name, invs := range map[string][]Invariant{
		"200 then 10000": {inv(200), inv(10000)},
		"10000 then 200": {inv(10000), inv(200)},
	} {
		t.Run(name, func(t *testing.T) {
			p := greenProof()
			stall := obsAt("O-3", "probe_stall_ms", "public.t", 500)
			stall.Probe = ProbeWrite
			p.Observations = append(p.Observations, stall)
			p.Invariants = invs
			p.Attacks = append(p.Attacks, Attack{ID: "ATK-005b", Origin: OriginCatalog, Params: AttackParams{},
				Status: AttackHeld, Invariant: "write_stall_budget.public.t", Evidence: []string{"O-3"}, Report: "r"})
			if got, reasons := Evaluate(p); got == VerdictGreen {
				t.Fatalf("duplicate invariant ids gave green (reasons %v)", reasons)
			}
		})
	}
	t.Run("same budget twice is still ambiguous", func(t *testing.T) {
		p := greenProof()
		p.Invariants = []Invariant{inv(200), inv(200)}
		wantVerdict(t, p, VerdictAmber)
	})
}

// Finding 3: a positive literal above the representable range is a real,
// huge value: over every budget, nonzero for counts. Negative stays unusable.
func TestVerdictHugeExponents(t *testing.T) {
	runVerdictCases(t, []struct {
		name   string
		mutate func(p *Proof)
		want   Verdict
	}{
		{"stall 1e1000 ms is over budget", func(p *Proof) { p.Observations[0].Value = lit("1e1000") }, VerdictRed},
		{"stall 1e999999999 ms is over budget", func(p *Proof) { p.Observations[0].Value = lit("1e999999999") }, VerdictRed},
		{"invalid index count 1e1000 is nonzero", func(p *Proof) { p.Observations[1].Value = lit("1e1000") }, VerdictRed},
		{"invalid index count 1e-1000 is nonzero", func(p *Proof) { p.Observations[1].Value = lit("1e-1000") }, VerdictRed},
		{"stall 1e-1000 ms is within budget", func(p *Proof) { p.Observations[0].Value = lit("1e-1000") }, VerdictGreen},
		{"stall -1e1000 is unusable", func(p *Proof) { p.Observations[0].Value = lit("-1e1000") }, VerdictAmber},
		{"stall NaN is unusable", func(p *Proof) { p.Observations[0].Value = lit("NaN") }, VerdictAmber},
		{"huge distinct row counts are broken", func(p *Proof) {
			b, a := obsAt("O-3", "row_count_before", "public.t", 0), obsAt("O-4", "row_count_after", "public.t", 0)
			b.Value, a.Value = lit("1e1000"), lit("1.0000000001e1000")
			withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"}, b, a)(p)
		}, VerdictRed},
		{"huge equal row counts written differently hold", func(p *Proof) {
			b, a := obsAt("O-3", "row_count_before", "public.t", 0), obsAt("O-4", "row_count_after", "public.t", 0)
			b.Value, a.Value = lit("1e1000"), lit("10.0e999")
			withInvariant("rows_preserved.public.t", []string{"O-3", "O-4"}, b, a)(p)
		}, VerdictGreen},
	})
}

// Finding 4: []byte holding JSON is canonicalized like json.RawMessage.
func TestCanonicalJSONBytesEqualRawMessage(t *testing.T) {
	in := "{ \"b\": 1, \"a\": [ 9007199254740993 ] }"
	raw, err := CanonicalJSON(json.RawMessage(in))
	if err != nil {
		t.Fatal(err)
	}
	b, err := CanonicalJSON([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(b) || string(b) != `{"a":[9007199254740993],"b":1}` {
		t.Fatalf("[]byte gave %s, json.RawMessage gave %s", b, raw)
	}
}
