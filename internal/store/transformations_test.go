//go:build integration

package store

import (
	"reflect"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

func TestCurrentManifestUsesStoredTransformations(t *testing.T) {
	f := newFx(t)
	want := []proof.Transformation{{Kind: proof.ColumnChanged, Table: "public.t", Column: "a"}}
	c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Files: []File{vFile}, ExpectedTransformations: want})
	if err != nil {
		t.Fatal(err)
	}
	base := baseManifest()
	base.ExpectedTransformations = []proof.Transformation{{Kind: proof.ColumnChanged, Table: "public.other", Column: "b"}}
	m, err := f.s.CurrentManifest(f.ctx, c.ID, base)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.ExpectedTransformations, want) {
		t.Fatalf("manifest trusted supplied declarations: %+v", m.ExpectedTransformations)
	}
	c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version)
	if err != nil {
		t.Fatal(err)
	}
	forged := m
	forged.ExpectedTransformations = base.ExpectedTransformations
	if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, makeProof(t, c.ID, forged, proof.VerdictGreen), forged); err == nil {
		t.Fatal("recorded proof with different declarations")
	}
	c, err = f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, makeProof(t, c.ID, m, proof.VerdictGreen), m)
	if err != nil {
		t.Fatal(err)
	}
	empty := []proof.Transformation{}
	if _, err := f.s.UpdateChangeMeta(f.ctx, userActor(f.D), c.ID, c.Version, ChangeMeta{ExpectedTransformations: &empty}); err == nil {
		t.Fatal("edited declarations after proof")
	}
}
