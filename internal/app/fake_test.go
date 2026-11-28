package app

import (
	"context"
	"testing"

	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestFakeEngine_ReturnsExampleProofs(t *testing.T) {
	e := &FakeEngine{}
	e.Queue(proof.VerdictRed, proof.VerdictAmber, proof.VerdictGreen)
	ch := Change{Change: store.Change{ID: 7}, Files: []store.File{{Kind: "V", Name: "V1__x.sql", Body: []byte("select 1"), Transactional: true}}}
	base, err := e.Manifest(context.Background(), ch)
	if err != nil {
		t.Fatal(err)
	}
	base.Files = []proof.ManifestFile{{Name: "V1__x.sql", Role: proof.RoleForward, Transactional: true, SHA: proof.FileSHA([]byte("select 1"))}}
	mSHA, _ := base.ManifestSHA()
	for _, want := range []proof.Verdict{proof.VerdictRed, proof.VerdictAmber, proof.VerdictGreen} {
		p, err := e.Rehearse(context.Background(), ch, base)
		if err != nil {
			t.Fatal(err)
		}
		if got := proof.ComputeVerdict(p); got != want || p.Verdict != want {
			t.Fatalf("verdict %s/%s, want %s", got, p.Verdict, want)
		}
		if d, _ := proof.Digest(p); d != p.ProofDigest {
			t.Fatal("digest not recomputed")
		}
		if p.ManifestSHA != mSHA || p.Change.ID != "CR-7" || p.Change.Files[0].SHA != base.Files[0].SHA {
			t.Fatalf("proof not bound to the change: %s %s %+v", p.ManifestSHA, p.Change.ID, p.Change.Files)
		}
	}
	if _, err := e.Rehearse(context.Background(), ch, base); err == nil {
		t.Fatal("empty queue must fail, not invent a verdict")
	}
}
