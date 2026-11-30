//go:build integration

package store

import (
	"github.com/pgairlock/pgairlock/pkg/proof"
	"testing"
)

func TestEngineSweepPreservesCurrentTransformations(t *testing.T) {
	f := newFx(t)
	delta := int64(1)
	c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "transform", Files: []File{vFile}, ExpectedTransformations: []proof.Transformation{{Kind: proof.RowCountDelta, Table: "public.t", Delta: &delta}}})
	if err != nil {
		t.Fatal(err)
	}
	c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version)
	if err != nil {
		t.Fatal(err)
	}
	m := f.manifestFor(t, c)
	if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, makeProof(t, c.ID, m, proof.VerdictGreen), m); err != nil {
		t.Fatal(err)
	}
	if n, err := f.s.SweepEngineUpgrade(f.ctx, "0.1.0"); err != nil || n != 0 {
		t.Fatalf("current proof staled: %d %v", n, err)
	}
}
