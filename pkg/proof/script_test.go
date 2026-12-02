package proof

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/schema"
)

// scriptProof is greenProof as a v2 proof of a Flyway script: the same
// statement, alone in its batch of a segment without a transaction.
func scriptProof() Proof {
	p := greenProof()
	p.Schema = SchemaProofV2
	p.Change.Files = nil
	p.Change.Source = &Source{Tool: "flyway", ToolVersion: "13.13.0", VersionSource: "flag",
		Config:  map[string]string{"postgresql.transactional.lock": "false"},
		Files:   []SourceFile{{Path: "V2__idx.sql", SHA: sha('2')}},
		Pending: []string{"2"}, Facts: []SourceFact{}}
	p.Change.Segments = []ScriptSegment{{Tx: false, Savepoints: SavepointsNone, Batches: []ScriptBatch{
		{Issuer: IssuerMigration, SHA: sha('7'), Statements: []ScriptStatement{{N: 1, Origin: Origin{Path: "V2__idx.sql", Line: 1, Migration: "2"}}}},
	}}}
	sha, err := ScriptSHA(*p.Change.Source, p.Change.Segments)
	if err != nil {
		panic(err)
	}
	p.Change.ScriptSHA = sha
	return p
}

// addFact records fact f with an observation of typ and an invariant of kind
// with status st citing it.
func addFact(p *Proof, f SourceFact, typ, kind string, st InvariantStatus) {
	p.Change.Source.Facts = append(p.Change.Source.Facts, f)
	id := "O-7" + string(rune('0'+len(p.Change.Source.Facts)))
	p.Observations = append(p.Observations, Observation{ID: id, Type: typ, Subject: FactSubject(f), Value: num(1),
		ScheduledAt: "2026-11-28T10:00:00Z", StartedAt: "2026-11-28T10:00:00Z", SHA: sha('8')})
	if kind != "" {
		p.Invariants = append(p.Invariants, Invariant{ID: kind + "." + FactSubject(f), Required: true, Status: st, Evidence: []string{id}})
	}
}

func TestScriptProof_GreenBaseline(t *testing.T) {
	if v, reasons := Evaluate(scriptProof()); v != VerdictGreen {
		t.Fatalf("verdict %s, want green: %v", v, reasons)
	}
}

// Concurrent operations are judged on the segment and the batch they run in (v2).
func TestScriptProof_ConcurrentInTransaction(t *testing.T) {
	p := scriptProof()
	p.Change.Segments[0].Tx = true
	if v, reasons := Evaluate(p); v != VerdictRed || !strings.Contains(strings.Join(reasons, "\n"), "cannot run inside a transaction block (segment 1, batch 1)") {
		t.Errorf("tx segment: %s %v", v, reasons)
	}
	// Two statements in one call outside a transaction segment: one implicit transaction.
	p = scriptProof()
	b := &p.Change.Segments[0].Batches[0]
	b.Statements = append(b.Statements, ScriptStatement{N: 2, Origin: Origin{Path: "V2__idx.sql", Line: 2, Migration: "2"}})
	if v, reasons := Evaluate(p); v != VerdictRed || !strings.Contains(strings.Join(reasons, "\n"), "implicit transaction") {
		t.Errorf("implicit batch: %s %v", v, reasons)
	}
	// A statement the script does not run is ambiguous.
	p = scriptProof()
	p.Change.Segments[0].Batches[0].Statements[0].N = 2
	if v, _ := Evaluate(p); v == VerdictGreen {
		t.Error("statement missing from the script: green")
	}
}

// M-AC6b: a declared fact adds a required source_semantics_declared invariant
// that is never verified, so the proof is at best amber, whatever its status says.
func TestDeclared_CapsAtAmber(t *testing.T) {
	f := SourceFact{Kind: FactDeclared, Name: "prisma.parse", Detail: "--prisma-parse=split"}
	for _, st := range []InvariantStatus{StatusUnobserved, StatusHeld} {
		p := scriptProof()
		addFact(&p, f, ObsSourceFact, InvSourceDeclared, st)
		if v, reasons := Evaluate(p); v != VerdictAmber || !strings.Contains(strings.Join(reasons, "\n"), "declared") {
			t.Errorf("status %s: %s %v", st, v, reasons)
		}
	}
	// Without the invariant the fact is not covered: still not green.
	p := scriptProof()
	addFact(&p, f, ObsSourceFact, "", "")
	if v, reasons := Evaluate(p); v != VerdictAmber || !strings.Contains(strings.Join(reasons, "\n"), "source_semantics_declared.prisma.parse") {
		t.Errorf("uncovered: %s %v", v, reasons)
	}
}

// Flyway's lock transaction makes a non-transactional CREATE INDEX
// CONCURRENTLY wait forever (verified with Flyway 13.13.0): red, with the fix.
func TestRunnerHang_Red(t *testing.T) {
	f := SourceFact{Kind: FactUnreproduced, Name: "flyway.postgresql.transactional.lock", Migration: "2", Path: "V2__idx.sql", Detail: "lock"}
	for _, st := range []InvariantStatus{StatusBroken, StatusHeld} {
		p := scriptProof()
		addFact(&p, f, ObsToolRunnerHang, InvToolRunnerCompletes, st)
		v, reasons := Evaluate(p)
		if v != VerdictRed || !strings.Contains(strings.Join(reasons, "\n"), "set flyway.postgresql.transactional.lock=false") {
			t.Errorf("status %s: %s %v", st, v, reasons)
		}
	}
}

// Review of #297: tool_runner_completes without a hang observation is never held:
// pgairlock does not run the tool's runner, so completion is never observed.
func TestRunnerCompletesWithoutHangIsAmber(t *testing.T) {
	f := SourceFact{Kind: FactUnreproduced, Name: "flyway.postgresql.transactional.lock", Migration: "2", Path: "V2__idx.sql", Detail: "lock"}
	p := scriptProof()
	addFact(&p, f, ObsSourceFact, InvToolRunnerCompletes, StatusHeld)
	if v, reasons := Evaluate(p); v != VerdictAmber {
		t.Errorf("held runner completion without evidence: %s %v, want amber", v, reasons)
	}
}

// An unreproduced fact without a known outcome, and a fact of an unknown kind, are amber.
func TestUnreproducedAndUnknownFacts_Amber(t *testing.T) {
	for _, f := range []SourceFact{
		{Kind: FactUnreproduced, Name: "flyway.postgresql.transactional.lock", Migration: "2", Path: "V2__idx.sql", Detail: "lock"},
		{Kind: "rumoured", Name: "x.y", Detail: "?"},
	} {
		p := scriptProof()
		addFact(&p, f, ObsSourceFact, InvSourceUnreproduced, StatusHeld)
		if v, reasons := Evaluate(p); v != VerdictAmber {
			t.Errorf("%s: %s %v", f.Kind, v, reasons)
		}
	}
}

// A v2 proof built in Go is valid against proof.v2.json and has no change.files;
// v1 is unchanged.
func TestScriptProof_SchemaValid(t *testing.T) {
	p := scriptProof()
	addFact(&p, SourceFact{Kind: FactDeclared, Name: "prisma.parse", Detail: "split"}, ObsSourceFact, InvSourceDeclared, StatusUnobserved)
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"files":[{"name"`) {
		t.Errorf("v2 proof carries change.files: %s", b)
	}
	if err := schema.Validate("proof.v2.json", b); err != nil {
		t.Fatalf("v2: %v\n%s", err, b)
	}
	if err := schema.Validate("proof.v1.json", b); err == nil {
		t.Error("proof.v1.json accepts a v2 proof")
	}
	var back Proof
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	d1, _ := Digest(p)
	d2, _ := Digest(back)
	if d1 != d2 {
		t.Errorf("digest changes on a round trip: %s %s", d1, d2)
	}
	v1, _ := json.Marshal(greenProof())
	if err := schema.Validate("proof.v1.json", v1); err != nil || strings.Contains(string(v1), "script_sha") {
		t.Errorf("v1: %v %s", err, v1)
	}
}

// The v2 example's stored verdict and digest are what the code computes.
func TestProofV2ExampleAgreesWithCode(t *testing.T) {
	p := loadProofExample(t, "proof-v2-red.json")
	if v, reasons := Evaluate(p); v != VerdictRed || v != p.Verdict || !strings.Contains(strings.Join(reasons, "\n"), "transactional.lock=false") {
		t.Fatalf("verdict %s (stored %s): %v", v, p.Verdict, reasons)
	}
	if d, err := Digest(p); err != nil || d != p.ProofDigest {
		t.Fatalf("digest %s, stored %s (%v)", d, p.ProofDigest, err)
	}
	out, _ := json.Marshal(p)
	if err := schema.Validate("proof.v2.json", out); err != nil {
		t.Fatal(err)
	}
}
