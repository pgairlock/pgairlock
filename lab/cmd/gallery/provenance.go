package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/schema"
)

// ProvenanceSchema identifies docs/gallery/<case>/provenance.json.
const ProvenanceSchema = "pgairlock.gallery-provenance/v1"

// Provenance records what a case's committed proofs were produced from
// (spec 2026-12-01-failure-gallery, "Docs page"): the commit, the template
// recipe, a hash of every case file, the tool and the lab, and per variant
// the manifest the proof's manifest_sha binds.
type Provenance struct {
	Schema       string                       `json:"schema"`
	Case         string                       `json:"case"`
	Commit       string                       `json:"commit"`
	Generated    string                       `json:"generated"` // date of the rehearsals (YYYY-MM-DD)
	RecipeSHA256 string                       `json:"recipe_sha256"`
	Template     Template                     `json:"template"`
	BudgetMS     int64                        `json:"budget_ms"`
	Files        map[string]string            `json:"files"` // case file -> sha256:<hex> of its bytes
	Tool         ToolInfo                     `json:"tool"`
	Lab          LabInfo                      `json:"lab"`
	Variants     map[string]VariantProvenance `json:"variants"`
}

type ToolInfo struct {
	EngineVersion string `json:"engine_version"`
	GoVersion     string `json:"go_version"`
}

// LabInfo describes where the numbers were measured; they are not production numbers.
type LabInfo struct {
	Machine       string `json:"machine"`
	ServerVersion string `json:"server_version"`
}

type VariantProvenance struct {
	Proof       string         `json:"proof"` // relative to the docs directory
	ProofDigest string         `json:"proof_digest"`
	Manifest    proof.Manifest `json:"manifest"`
}

// Docs is a case's committed docs directory: docs/gallery/<case>.
type Docs struct {
	Dir        string
	Provenance Provenance
	Proofs     map[string]proof.Proof // by variant
	raw        map[string][]byte
}

var variants = []string{VarIncident, VarFixed}

func proofPath(variant, ext string) string { return "proofs/" + variant + "." + ext }

// LoadDocs reads provenance.json and the variant proofs. It only parses;
// VerifyProvenance decides whether they belong to the case.
func LoadDocs(dir string) (*Docs, error) {
	d := &Docs{Dir: dir, Proofs: map[string]proof.Proof{}, raw: map[string][]byte{}}
	b, err := os.ReadFile(filepath.Join(dir, "provenance.json"))
	if err != nil {
		return nil, err
	}
	if err := strictDecode(b, &d.Provenance); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "provenance.json"), err)
	}
	for _, v := range variants {
		path := filepath.Join(dir, filepath.FromSlash(proofPath(v, "json")))
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var p proof.Proof
		if err := strictDecode(b, &p); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		d.Proofs[v], d.raw[v] = p, b
	}
	return d, nil
}

func strictDecode(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// caseFileHashes hashes every file the case lists.
func caseFileHashes(c *Case) (map[string]string, error) {
	out := map[string]string{}
	for _, f := range c.Files {
		b, err := os.ReadFile(filepath.Join(c.Dir, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		out[f] = proof.FileSHA(b)
	}
	return out, nil
}

func (c *Case) variant(name string) *Variant {
	if name == VarIncident {
		return c.Incident
	}
	return c.Fixed
}

// VerifyProvenance checks that the committed proofs belong to the current
// case files (G-AC5): schema-valid, digest intact, verdict recomputed,
// manifest inputs (migration and undo bytes, budget, template) equal to the
// case, the outcome matching expect, and the provenance hashes equal to the
// current case files.
func VerifyProvenance(c *Case, d *Docs) []error {
	var errs []error
	errf := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	pv := d.Provenance
	if pv.Schema != ProvenanceSchema {
		errf("provenance schema %q, want %s", pv.Schema, ProvenanceSchema)
	}
	if pv.Case != c.ID {
		errf("provenance is for case %s, not %s", pv.Case, c.ID)
	}
	if pv.Template != *c.Template {
		errf("provenance template %s (%d rows), case template %s (%d rows)", pv.Template.Name, pv.Template.Rows, c.Template.Name, c.Template.Rows)
	}
	if recipe, err := RecipeHash(c); err != nil {
		errf("recipe: %v", err)
	} else if recipe != pv.RecipeSHA256 {
		errf("template recipe hash %s differs from the provenance %s", recipe, pv.RecipeSHA256)
	}
	if pv.BudgetMS != c.BudgetMS {
		errf("provenance budget %d ms, case budget %d ms", pv.BudgetMS, c.BudgetMS)
	}
	hashes, err := caseFileHashes(c)
	if err != nil {
		errf("case files: %v", err)
	}
	for _, f := range sortedKeys(hashes) {
		switch got, ok := pv.Files[f]; {
		case !ok:
			errf("case file %s has no provenance hash", f)
		case got != hashes[f]:
			errf("provenance hash of %s differs from the case file", f)
		}
	}
	for _, f := range sortedKeys(pv.Files) {
		if _, ok := hashes[f]; !ok {
			errf("provenance hashes %s, which the case does not list", f)
		}
	}
	for _, name := range variants {
		errs = append(errs, verifyVariant(c, d, name)...)
	}
	return errs
}

func verifyVariant(c *Case, d *Docs, name string) []error {
	var errs []error
	errf := func(format string, a ...any) { errs = append(errs, fmt.Errorf(name+": "+format, a...)) }
	v := c.variant(name)
	p, raw := d.Proofs[name], d.raw[name]
	vp, ok := d.Provenance.Variants[name]
	if !ok {
		errf("no provenance entry")
		return errs
	}
	if vp.Proof != proofPath(name, "json") {
		errf("provenance names proof %s, want %s", vp.Proof, proofPath(name, "json"))
	}
	if err := schema.Validate(schema.ProofSchemaFor(raw), raw); err != nil {
		errf("proof is not schema-valid: %v", err)
	}
	if dg, err := proof.Digest(p); err != nil || dg != p.ProofDigest {
		errf("proof digest %s does not match its content (%s, %v)", p.ProofDigest, dg, err)
	}
	if vp.ProofDigest != p.ProofDigest {
		errf("provenance proof_digest %s, proof %s", vp.ProofDigest, p.ProofDigest)
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		errf("proof states verdict %s, observations give %s", p.Verdict, got)
	}
	if sha, err := vp.Manifest.ManifestSHA(); err != nil || sha != p.ManifestSHA {
		errf("manifest in the provenance hashes to %s, the proof's manifest_sha is %s", sha, p.ManifestSHA)
	}

	// Migration and undo bytes: manifest files and proof change files.
	type file struct {
		name string
		role proof.FileRole
	}
	want := []file{{v.File, proof.RoleForward}}
	if v.Undo != nil {
		want = append(want, file{*v.Undo, proof.RoleUndo})
	}
	if len(vp.Manifest.Files) != len(want) {
		errf("manifest has %d files, the case variant %d", len(vp.Manifest.Files), len(want))
	}
	if len(p.Change.Files) != len(want) {
		errf("proof has %d change files, the case variant %d", len(p.Change.Files), len(want))
	}
	for i, f := range want {
		b, err := os.ReadFile(filepath.Join(c.Dir, f.name))
		if err != nil {
			errf("%v", err)
			continue
		}
		sha := proof.FileSHA(b)
		if i < len(vp.Manifest.Files) {
			mf := vp.Manifest.Files[i]
			if mf.Name != f.name || mf.Role != f.role || mf.SHA != sha {
				errf("manifest file %s (%s, %s) is not the case file %s (%s, %s)", mf.Name, mf.Role, mf.SHA, f.name, f.role, sha)
			}
		}
		if i < len(p.Change.Files) {
			cf := p.Change.Files[i]
			if cf.Name != f.name || cf.SHA != sha {
				errf("proof file %s (%s) is not the case file %s (%s)", cf.Name, cf.SHA, f.name, sha)
			}
		}
	}

	// Budget: every manifest budget and every budgeted invariant.
	if len(vp.Manifest.Budgets) == 0 {
		errf("manifest has no budgets")
	}
	for _, id := range sortedKeys(vp.Manifest.Budgets) {
		if b := vp.Manifest.Budgets[id]; b != c.BudgetMS {
			errf("manifest budget %s = %d ms, case budget %d ms", id, b, c.BudgetMS)
		}
	}
	for _, inv := range p.Invariants {
		if inv.BudgetMS != nil && *inv.BudgetMS != c.BudgetMS {
			errf("invariant %s budget %d ms, case budget %d ms", inv.ID, *inv.BudgetMS, c.BudgetMS)
		}
	}
	for _, e := range checkProof(c, v.Expect, p) {
		errf("outcome does not match expect: %v", e)
	}
	return errs
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return slices.Clip(out)
}
