package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

// frozenRender is what `prove --proof` gave for a v1 (total_latency) proof
// before the lock_wait/v1 evaluation mode existed: the exit code, the stored
// and recomputed verdict, and sha256 of the normalized --json envelope (which
// holds the reasons and the rendered content) for md and sarif, and the
// digest the code computes.
type frozenRender struct {
	Exit     int    `json:"exit"`
	Verdict  string `json:"verdict"`
	Digest   string `json:"digest"`
	MDSHA    string `json:"md_sha"`
	SARIFSHA string `json:"sarif_sha"`
	// Computed directly, also for proofs the current schema refuses (the
	// older case-study proofs predate change.class): Evaluate's verdict and
	// reasons, and render.Markdown.
	Computed    string `json:"computed"`
	ReasonsSHA  string `json:"reasons_sha"`
	MarkdownSHA string `json:"markdown_sha"`
}

func sha(b []byte) string { s := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(s[:]) }

// TestVerdict_FrozenV1Proofs (L-AC6, spec 2026-12-01-lock-attributed-stalls):
// historical red, amber and green proofs without an evaluation field (copied
// minified into testdata/frozen-v1 from schema/examples and the e-commerce case
// study; seven of those predate change.class, so `prove` refuses them and only
// the direct Evaluate and Markdown results are meaningful for them) keep the verdicts, reasons and Markdown/SARIF output they had before
// lock_wait/v1, byte for byte. The expectations in frozen-v1.json were taken on
// the code before the change (go test ./internal/cli -run TestVerdict_FrozenV1Proofs -update).
func TestVerdict_FrozenV1Proofs(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "frozen-v1", "*.json"))
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no frozen v1 proofs: %v", err)
	}
	sort.Strings(inputs)
	got := map[string]frozenRender{}
	for _, in := range inputs {
		b, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		var p proof.Proof
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatal(err)
		}
		if p.Evaluation != "" {
			t.Fatalf("%s: a frozen v1 proof has no evaluation field", in)
		}
		// Some case-study proofs carry a stale stored digest; what is frozen is
		// the digest the code computes, which new optional fields must not move.
		d, err := proof.Digest(p)
		if err != nil {
			t.Fatal(err)
		}
		v, reasons := proof.Evaluate(p)
		rb, _ := json.Marshal(reasons)
		r := frozenRender{Verdict: string(p.Verdict), Digest: d, Computed: string(v), ReasonsSHA: sha(rb),
			MarkdownSHA: sha([]byte(render.Markdown(p)))}
		for _, f := range []string{"md", "sarif"} {
			out, stderr, code := runCLI(t, nil, "prove", "--json", "--proof", in, "--format", f)
			if f == "md" {
				r.Exit, r.MDSHA = code, sha([]byte(normalize(out)))
			} else {
				r.SARIFSHA = sha([]byte(normalize(out)))
			}
			if stderr != "" {
				t.Errorf("%s %s: stderr %s", in, f, stderr)
			}
		}
		got[filepath.Base(in)] = r
	}
	golden := filepath.Join("testdata", "frozen-v1.json")
	if *updateGolden {
		b, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(golden, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]frozenRender
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Errorf("frozen-v1.json has %d proofs, testdata/frozen-v1 has %d", len(want), len(got))
	}
	for name, w := range want {
		if g := got[name]; g != w {
			t.Errorf("%s: v1 output changed:\n got %+v\nwant %+v", name, g, w)
		}
	}
}
