package proof

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pgairlock/pgairlock/schema"
)

const examplesDir = "../../schema/examples"

func loadProofExample(t *testing.T, name string) Proof {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(examplesDir, name))
	if err != nil {
		t.Fatal(err)
	}
	var p Proof
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("%s does not decode into proof.Proof: %v", name, err)
	}
	return p
}

// The stored verdict and digest of each example must be what the code computes,
// and the Go types must round-trip the examples into schema-valid JSON.
func TestProofExamplesAgreeWithCode(t *testing.T) {
	for _, v := range []Verdict{VerdictRed, VerdictAmber, VerdictGreen} {
		name := "proof-" + string(v) + ".json"
		t.Run(name, func(t *testing.T) {
			p := loadProofExample(t, name)
			if p.Verdict != v {
				t.Fatalf("stored verdict %s, file name says %s", p.Verdict, v)
			}
			if got, reasons := Evaluate(p); got != v {
				t.Fatalf("ComputeVerdict = %s, stored %s (reasons %v)", got, v, reasons)
			}
			d, err := Digest(p)
			if err != nil {
				t.Fatal(err)
			}
			if d != p.ProofDigest {
				t.Fatalf("stored proof_digest %s, computed %s", p.ProofDigest, d)
			}
			if err := ValidateAINotes(p); err != nil {
				t.Fatalf("ai_notes: %v", err)
			}
			out, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate("proof.v1.json", out); err != nil {
				t.Fatalf("Go round-trip is not schema-valid: %v", err)
			}
		})
	}
}

func TestGoBuiltDocumentsAreSchemaValid(t *testing.T) {
	p := greenProof()
	p.Warnings, p.NotChecked, p.AINotes, p.Runs = nil, nil, nil, nil
	b, _ := json.Marshal(p)
	if err := schema.Validate("proof.v1.json", b); err != nil {
		t.Errorf("greenProof: %v", err)
	}
	mb, _ := json.Marshal(baseManifest())
	if err := schema.Validate("manifest.v1.json", mb); err != nil {
		t.Errorf("baseManifest: %v", err)
	}
	empty := baseManifest()
	empty.Rules, empty.Attacks, empty.AttackParams, empty.Budgets = nil, nil, nil, nil
	eb, _ := json.Marshal(empty)
	if err := schema.Validate("manifest.v1.json", eb); err != nil {
		t.Errorf("manifest with nil lists: %v", err)
	}
}

// The green example is rehearsed under the example manifest.
func TestGreenExampleManifestSHA(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(examplesDir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	got, err := m.ManifestSHA()
	if err != nil {
		t.Fatal(err)
	}
	if p := loadProofExample(t, "proof-green.json"); p.ManifestSHA != got {
		t.Fatalf("proof-green manifest_sha %s, manifest.json hashes to %s", p.ManifestSHA, got)
	}
}

func TestChangeRequestExampleDecodes(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(examplesDir, "change-request.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cr ChangeRequest
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cr); err != nil {
		t.Fatal(err)
	}
	for _, f := range cr.Files {
		if f.SQL != "" && FileSHA([]byte(f.SQL)) != f.SHA {
			t.Errorf("%s: sha does not match sql bytes", f.Name)
		}
	}
	out, _ := json.Marshal(cr)
	if err := schema.Validate("change-request.v1.json", out); err != nil {
		t.Fatalf("Go round-trip is not schema-valid: %v", err)
	}
}
