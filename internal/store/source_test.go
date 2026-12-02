//go:build integration

package store

import (
	"reflect"
	"testing"

	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// flywaySource is a Flyway project whose only migration is a non-transactional
// CREATE INDEX CONCURRENTLY with the lock transaction off: no source fact, so
// a fixture proof of it can be green.
func flywaySource() Source {
	return Source{Spec: migsource.Spec{Tool: "flyway", ToolVersion: "13.13.0"}, Files: map[string][]byte{
		"flyway.conf": []byte("flyway.postgresql.transactional.lock=false\n"),
		"V2__idx.sql": vFile.Body,
	}}
}

// v2Proof is makeProof for a script: the manifest's description replaces the files.
func v2Proof(t *testing.T, crID int64, m proof.Manifest, v proof.Verdict) proof.Proof {
	t.Helper()
	v1 := m // makeProof checks its fixture as a v1 proof of one forward file
	v1.Schema, v1.Files = proof.SchemaManifestV1, []proof.ManifestFile{{Name: vFile.Name, Role: proof.RoleForward, SHA: proof.FileSHA(vFile.Body)}}
	p := makeProof(t, crID, v1, v)
	var err error
	if p.ManifestSHA, err = m.ManifestSHA(); err != nil {
		t.Fatal(err)
	}
	p.Schema = proof.SchemaProofV2
	p.Change.Files, p.Change.Source, p.Change.Segments, p.Change.ScriptSHA = nil, m.Source, m.Segments, m.ScriptSHA
	p.Change.Statements[0].File = "V2__idx.sql" // the origin path
	if got, reasons := proof.Evaluate(p); got != v {
		t.Fatalf("v2 fixture proof is %s, want %s: %v", got, v, reasons)
	}
	if p.ProofDigest, err = proof.Digest(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// #295: a change request carries a migration source; it round-trips through
// the store, its manifest is v2 with the script the shared loader builds, a
// v2 proof is recorded and approved, and editing one source file makes it stale.
func TestChangeSource_RoundTripManifestV2AndStaleness(t *testing.T) {
	f := newFx(t)
	src := flywaySource()
	c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Title: "idx", Source: &src})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.ChangeSource(f.ctx, c.ID)
	if err != nil || got == nil || !reflect.DeepEqual(*got, src) {
		t.Fatalf("source round trip: %+v, %v", got, err)
	}
	if files, err := f.s.ChangeFiles(f.ctx, c.ID); err != nil || len(files) != 0 {
		t.Fatalf("a source change has single files: %v %v", files, err)
	}

	m := f.manifestFor(t, c)
	res, err := migsource.LoadFiles(src.Spec, src.Files)
	if err != nil {
		t.Fatal(err)
	}
	want, err := migsource.Describe(res)
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != proof.SchemaManifestV2 || m.Files != nil || m.ScriptSHA != want.ScriptSHA ||
		!reflect.DeepEqual(*m.Source, want.Source) || !reflect.DeepEqual(m.Segments, want.Segments) {
		t.Fatalf("manifest is not the loader's v2 description: %+v", m)
	}

	if c, err = f.s.LintChange(f.ctx, userActor(f.D), c.ID, c.Version); err != nil {
		t.Fatal(err)
	}
	// A v2 proof of another script is refused.
	forged := m
	forged.ScriptSHA = shaOf('f')
	if _, err := f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, v2Proof(t, c.ID, forged, proof.VerdictGreen), forged); err == nil {
		t.Fatal("recorded a proof of another script")
	}
	p := v2Proof(t, c.ID, m, proof.VerdictGreen)
	if c, err = f.s.RecordProof(f.ctx, userActor(f.D), c.ID, c.Version, p, m); err != nil {
		t.Fatal(err)
	}
	if c.Status != policy.RehearsedGreen {
		t.Fatalf("status %s", c.Status)
	}
	if res, err := f.s.Decide(f.ctx, userActor(f.B), approveReq(c, p, f.envA)); err != nil || res.Status != policy.Approved {
		t.Fatalf("approve v2 proof: %+v %v", res, err)
	}

	// Editing one source file: the change goes stale and the old manifest no longer binds.
	c, err = f.s.GetChange(f.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	edited := flywaySource()
	edited.Files["V2__idx.sql"] = []byte("CREATE INDEX CONCURRENTLY i2 ON public.t (a);")
	if c, err = f.s.EditChangeSource(f.ctx, userActor(f.D), c.ID, c.Version, edited); err != nil {
		t.Fatal(err)
	}
	if c.Status != policy.Stale {
		t.Fatalf("status after editing a source file: %s", c.Status)
	}
	m2 := f.manifestFor(t, c)
	oldSHA, _ := m.ManifestSHA()
	newSHA, _ := m2.ManifestSHA()
	if m2.ScriptSHA == m.ScriptSHA || oldSHA == newSHA {
		t.Fatal("editing a source file kept script_sha / manifest_sha")
	}
	// Changing only the settings (a declared pending selection) changes the binding too.
	settings := edited
	settings.Pending = "after:1"
	if c, err = f.s.EditChangeSource(f.ctx, userActor(f.D), c.ID, c.Version, settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.s.ChangeSource(f.ctx, c.ID); got == nil || got.Pending != "after:1" {
		t.Fatalf("settings not stored: %+v", got)
	}
}

// A change has single files or a source, never both or neither.
func TestChangeSource_ExclusiveWithFiles(t *testing.T) {
	f := newFx(t)
	src := flywaySource()
	for _, in := range []ChangeInput{
		{ProjectID: f.PA.ID, Files: []File{vFile}, Source: &src},
		{ProjectID: f.PA.ID},
	} {
		if _, err := f.s.CreateChange(f.ctx, userActor(f.D), in); err == nil {
			t.Errorf("created %+v", in)
		}
	}
	// A single-file change cannot be edited into a source change, nor back.
	c, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Files: []File{vFile}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EditChangeSource(f.ctx, userActor(f.D), c.ID, c.Version, src); err == nil {
		t.Error("a single-file change became a source change")
	}
	s, err := f.s.CreateChange(f.ctx, userActor(f.D), ChangeInput{ProjectID: f.PA.ID, Source: &src})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EditChange(f.ctx, userActor(f.D), s.ID, s.Version, []File{vFile}); err == nil {
		t.Error("a source change got single files")
	}
}
