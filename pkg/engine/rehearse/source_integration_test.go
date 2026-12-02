//go:build integration

package rehearse_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
	"github.com/pgairlock/pgairlock/pkg/engine/source/flyway"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

func flywayScript(t *testing.T, dir, conf string) *source.Result {
	t.Helper()
	td := filepath.Join("..", "source", "flyway", "testdata")
	o := source.Options{Dir: filepath.Join(td, dir), ToolVersion: "13.13.0"}
	if conf != "" {
		o.ConfigFile = filepath.Join(td, conf)
	}
	r, err := flyway.Adapter{}.Load(o)
	if err != nil {
		t.Fatal(err)
	}
	return &r
}

func scriptOptions(t *testing.T, res *source.Result) rehearse.Options {
	t.Helper()
	opts := golden.TestOptions
	a := admin(t, opts)
	return rehearse.Options{Admin: a, Roles: roles(t, a), Template: opts.Database, ChangeID: "CR-1",
		FixtureSeed: int64(opts.Seed), Source: res, HoldMS: 1500}
}

// rehearseScript rehearses a script and checks the v2 contract: the proof and
// the manifest validate against the v2 schemas and agree on script_sha.
func rehearseScript(t *testing.T, o rehearse.Options) proof.Proof {
	t.Helper()
	res, err := rehearse.Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	p := res.Proof
	b, _ := json.Marshal(p)
	if p.Schema != proof.SchemaProofV2 {
		t.Fatalf("schema %s", p.Schema)
	}
	if err := schema.Validate("proof.v2.json", b); err != nil {
		t.Fatalf("proof does not validate against schema/proof.v2.json: %v\n%s", err, b)
	}
	shown := res.Manifest
	shown.Concurrency = 1 // the engine leaves qps and concurrency to the caller (internal/app sets them), as in v1
	mb, _ := json.Marshal(shown)
	if err := schema.Validate("manifest.v2.json", mb); err != nil {
		t.Fatalf("manifest does not validate against schema/manifest.v2.json: %v\n%s", err, mb)
	}
	if sha, _ := res.Manifest.ManifestSHA(); sha != p.ManifestSHA || res.Manifest.ScriptSHA != p.Change.ScriptSHA {
		t.Fatalf("manifest %s / script %s, proof %s / %s", sha, res.Manifest.ScriptSHA, p.ManifestSHA, p.Change.ScriptSHA)
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		t.Fatalf("stored verdict %s, computed %s", p.Verdict, got)
	}
	if d, _ := proof.Digest(p); d != p.ProofDigest {
		t.Fatal("digest mismatch")
	}
	v, reasons := proof.Evaluate(p)
	t.Logf("verdict %s", v)
	for _, r := range reasons {
		t.Logf("  reason: %s", r)
	}
	return p
}

// A Flyway directory rehearsed end to end (Flyway 13.13.0 semantics): with the
// default postgresql.transactional.lock, CREATE INDEX CONCURRENTLY in a
// non-transactional migration never finishes under Flyway: red, with the fix.
func TestRehearseScript_FlywayLockHangIsRed(t *testing.T) {
	p := rehearseScript(t, scriptOptions(t, flywayScript(t, "cic", "")))
	if p.Verdict != proof.VerdictRed || !strings.Contains(reasonsOf(p), "set flyway.postgresql.transactional.lock=false") {
		t.Fatalf("verdict %s: %s", p.Verdict, reasonsOf(p))
	}
	for _, tr := range p.Trials {
		if !tr.MigrationCompleted {
			t.Errorf("the script itself must run on the clone: %+v", tr)
		}
	}
}

// M-AC5: a failure names the migration and the path:line it was written at,
// in the trial and in the migration_failed observation.
func TestRehearseScript_OriginInObservations(t *testing.T) {
	p := rehearseScript(t, scriptOptions(t, flywayScript(t, "reindex", "")))
	if p.Verdict != proof.VerdictRed {
		t.Fatalf("verdict %s", p.Verdict)
	}
	want := "statement 3 (migration 2, V2__reindex.sql:1) failed: SQLSTATE 25001"
	found := false
	for _, o := range p.Observations {
		if o.Type == "migration_failed" && strings.Contains(o.Error, want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no migration_failed observation names %q: %+v", want, p.Observations)
	}
}

// M-AC9b on the engine path: a manifest computed for one script refuses
// another before anything runs.
func TestRehearseScript_BindingRefusesChangedScript(t *testing.T) {
	o := scriptOptions(t, flywayScript(t, "cic", ""))
	m, err := rehearse.Manifest(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != proof.SchemaManifestV2 || m.ScriptSHA == "" {
		t.Fatalf("manifest %+v", m)
	}
	o.Source = flywayScript(t, "cic", "")
	o.Source.Source.Config["postgresql.transactional.lock"] = "false"
	o.Source.Source.Facts = nil
	o.Manifest = &m
	if _, err := rehearse.Run(context.Background(), o); err == nil || !strings.Contains(err.Error(), "script changed") {
		t.Fatalf("changed script accepted: %v", err)
	}
}

// #307: a server with the adversary on (PGAIRLOCK_ADVERSARY) rehearses a
// migration source without it: no model call, the proof is written and its
// not_checked says why; the adversary stays a manifest input.
func TestRehearseScript_AdversarySkippedWithNotChecked(t *testing.T) {
	model := &fakeModel{family: "openai", answer: `{"round":1,"runs":[],"rejected":[],"confidence":"low"}`}
	o := scriptOptions(t, flywayScript(t, "cic", ""))
	o.Adversary = &rehearse.AdversaryOptions{Model: model, Label: "fake:openai/fake-1"}
	res, err := rehearse.Run(context.Background(), o)
	if err != nil {
		t.Fatalf("source rehearsal with the adversary on failed: %v", err)
	}
	if len(model.inputs) != 0 {
		t.Fatal("the model was called for a migration source")
	}
	found := false
	for _, nc := range res.Proof.NotChecked {
		found = found || (strings.Contains(nc.What, "adversary") && strings.Contains(nc.Why, "migration source"))
	}
	if !found {
		t.Fatalf("no not_checked entry for the skipped adversary: %+v", res.Proof.NotChecked)
	}
	inManifest := false
	for _, r := range res.Manifest.Attacks {
		inManifest = inManifest || r.ID == "adversary"
	}
	if !inManifest || res.Proof.Verdict != proof.VerdictRed {
		t.Fatalf("adversary in manifest %v, verdict %s", inManifest, res.Proof.Verdict)
	}
}
