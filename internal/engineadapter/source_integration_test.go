//go:build integration

package engineadapter

import (
	"context"
	"testing"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// #295: a source change goes through the server engine as the CLI's
// --from/--dir does: manifest v2 with the loader's description, a v2 proof
// bound to it, and lint findings named by file:line.
func TestSourceChange_ManifestRehearseLint(t *testing.T) {
	e := labEngine(t)
	ctx := context.Background()
	src := store.Source{Spec: migsource.Spec{Tool: "flyway", ToolVersion: "13.13.0"}, Files: map[string][]byte{
		"V3__col.sql": addColumn.Body,
		"V4__idx.sql": []byte("CREATE INDEX customer_interactions_note_idx ON customer_interactions (note);\n"),
	}}
	c := app.Change{Change: store.Change{ID: 7}, Source: &src}
	m, err := e.Manifest(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	res, err := migsource.LoadFiles(src.Spec, src.Files)
	if err != nil {
		t.Fatal(err)
	}
	d, err := migsource.Describe(res)
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != proof.SchemaManifestV2 || m.ScriptSHA != d.ScriptSHA {
		t.Fatalf("manifest %s script_sha %s, want v2 %s", m.Schema, m.ScriptSHA, d.ScriptSHA)
	}
	p, err := e.Rehearse(ctx, c, m)
	if err != nil {
		t.Fatal(err)
	}
	sha, _ := m.ManifestSHA()
	if p.Schema != proof.SchemaProofV2 || p.ManifestSHA != sha || p.Change.ScriptSHA != d.ScriptSHA {
		t.Fatalf("proof %s bound to %s (script %s)", p.Schema, p.ManifestSHA, p.Change.ScriptSHA)
	}
	findings, err := e.Lint(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	located := false
	for _, f := range findings {
		located = located || (len(f.Message) > len("V4__idx.sql:1:") && f.Message[:len("V4__idx.sql:1:")] == "V4__idx.sql:1:")
	}
	if !located {
		t.Fatalf("no lint finding located at V4__idx.sql:1: %+v", findings)
	}
}
