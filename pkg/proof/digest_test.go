package proof

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCanonicalJSON(t *testing.T) {
	in := map[string]any{"b": 1, "a": []any{map[string]any{"z": true, "y": "<&>"}}, "c": nil}
	got, err := CanonicalJSON(in)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":[{"y":"<&>","z":true}],"b":1,"c":null}`
	if string(got) != want {
		t.Fatalf("CanonicalJSON = %s, want %s", got, want)
	}
	// Raw JSON with whitespace and unsorted keys canonicalizes the same way.
	raw := json.RawMessage("{ \"c\" : null,\n \"b\": 1, \"a\": [ {\"z\": true, \"y\": \"<&>\"} ] }")
	got2, err := CanonicalJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if string(got2) != want {
		t.Fatalf("CanonicalJSON(raw) = %s, want %s", got2, want)
	}
}

func TestDigestExcludesItsOwnField(t *testing.T) {
	p := greenProof()
	d1, err := Digest(p)
	if err != nil {
		t.Fatal(err)
	}
	p.ProofDigest = d1
	if d2 := mustDigest(t, p); d1 != d2 {
		t.Fatalf("digest depends on proof_digest: %s vs %s", d1, d2)
	}
}

func TestDigestChangesWithContent(t *testing.T) {
	base := mustDigest(t, greenProof())
	mutations := map[string]func(p *Proof){
		"Schema":       func(p *Proof) { p.Schema += "-changed" },
		"Label":        func(p *Proof) { p.Label += "-changed" },
		"Change":       func(p *Proof) { p.Change.ID += "-changed" },
		"Trials":       func(p *Proof) { p.Trials[0].MigrationCompleted = false },
		"Invariants":   func(p *Proof) { p.Invariants[0].Status = StatusBroken },
		"Attacks":      func(p *Proof) { p.Attacks[0].Status = AttackBroke },
		"Warnings":     func(p *Proof) { p.Warnings = []Warning{{What: "changed", Evidence: []string{"O-1"}}} },
		"Runs":         func(p *Proof) { p.Runs = []Run{{Kind: "changed"}} },
		"Observations": func(p *Proof) { p.Observations[0].Value = num(41) },
		"Verdict":      func(p *Proof) { p.Verdict = VerdictAmber },
		"ManifestSHA":  func(p *Proof) { p.ManifestSHA = sha('9') },
		"AINotes":      func(p *Proof) { p.AINotes = []AINote{{Text: "x", Cites: []string{"O-1"}}} },
		"NotChecked":   func(p *Proof) { p.NotChecked = []NotChecked{{What: "a", Why: "b"}} },
		"Evaluation":   func(p *Proof) { p.Evaluation = EvalLockWaitV1 },
	}
	typ := reflect.TypeOf(Proof{})
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		if name == "ProofDigest" {
			continue
		} // Deliberately excluded; tested separately.
		mutate, ok := mutations[name]
		if !ok {
			t.Errorf("missing digest mutation for Proof.%s", name)
			continue
		}
		t.Run(name, func(t *testing.T) {
			p := greenProof()
			mutate(&p)
			if d := mustDigest(t, p); d == base {
				t.Fatalf("changing %s did not change the digest", name)
			}
		})
	}
}

// A proof built in Go with nil slices and the same proof decoded from JSON
// must have the same digest and serialize lists as [] (never null).
func TestDigestNilSlicesEqualEmpty(t *testing.T) {
	p := greenProof()
	p.Warnings, p.NotChecked, p.AINotes, p.Runs = nil, nil, nil, nil
	p.Invariants[0].Evidence = nil
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back Proof
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if mustDigest(t, p) != mustDigest(t, back) {
		t.Fatal("nil vs empty slices change the digest")
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"warnings", "not_checked", "ai_notes", "runs"} {
		if _, ok := m[k].([]any); !ok {
			t.Errorf("%s serialized as %v, want []", k, m[k])
		}
	}
}

func mustDigest(t *testing.T, p Proof) string {
	t.Helper()
	d, err := Digest(p)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Files keep execution order: swapping two files changes the digest.
func TestDigestChangesWithFileOrder(t *testing.T) {
	two := func(swap bool) Proof {
		p := greenProof()
		p.Change.Files = append(p.Change.Files, ChangeFile{Name: "U2__idx.sql", Transactional: true, SHA: sha('6')})
		if swap {
			p.Change.Files[0], p.Change.Files[1] = p.Change.Files[1], p.Change.Files[0]
		}
		return p
	}
	if mustDigest(t, two(false)) == mustDigest(t, two(true)) {
		t.Fatal("swapping file order did not change the digest")
	}
}
