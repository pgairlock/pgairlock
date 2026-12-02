package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Paths from this package directory to the committed gallery, its docs and
// the generated site pages.
var (
	testGalleryRoot = filepath.Join("..", "..", "gallery")
	testDocsRoot    = filepath.Join("..", "..", "..", "docs", "gallery")
	testSiteRoot    = filepath.Join("..", "..", "..", "docs", "site", "src", "content", "docs", "gallery")
)

func committedCases(t *testing.T) []*Case {
	t.Helper()
	cases, err := LoadAll(testGalleryRoot)
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

// committedDocs loads docs/gallery/<case> of every reproducible case.
func committedDocs(t *testing.T, cases []*Case) map[string]*Docs {
	t.Helper()
	out := map[string]*Docs{}
	for _, c := range cases {
		if !c.Reproducible {
			continue
		}
		d, err := LoadDocs(filepath.Join(testDocsRoot, c.ID))
		if err != nil {
			t.Fatalf("case %s: %v (regenerate with scripts/gallery.sh regen -case %s)", c.ID, err, c.ID)
		}
		out[c.ID] = d
	}
	return out
}

// G-AC5: every page, and the index, equals what the generator writes from
// the committed case files, proofs and provenance; no page without a case.
func TestGalleryPagesFresh(t *testing.T) {
	cases := committedCases(t)
	docs := committedDocs(t, cases)
	want := map[string]string{"index.md": RenderIndex(cases, docs)}
	for _, c := range cases {
		page, err := RenderPage(c, docs[c.ID])
		if err != nil {
			t.Fatalf("case %s: %v", c.ID, err)
		}
		want[c.ID+".md"] = page
	}
	for name, body := range want {
		got, err := os.ReadFile(filepath.Join(testSiteRoot, name))
		if err != nil {
			t.Errorf("%s: %v (run scripts/gallery.sh pages)", name, err)
			continue
		}
		if string(got) != body {
			t.Errorf("%s is stale: regenerate with scripts/gallery.sh pages (or regen on the lab)\n%s", name, firstDiff(string(got), body))
		}
	}
	entries, err := os.ReadDir(testSiteRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := want[e.Name()]; !ok {
			t.Errorf("%s has no gallery case", filepath.Join(testSiteRoot, e.Name()))
		}
	}
}

func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < max(len(g), len(w)); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return "line " + itoa(i+1) + ":\n  committed: " + gl + "\n  generated: " + wl
		}
	}
	return ""
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

// G-AC5: the committed proofs belong to the current case files.
func TestGalleryProofProvenance(t *testing.T) {
	cases := committedCases(t)
	docs := committedDocs(t, cases)
	n := 0
	for _, c := range cases {
		if !c.Reproducible {
			continue
		}
		n++
		if errs := VerifyProvenance(c, docs[c.ID]); len(errs) > 0 {
			t.Errorf("case %s:\n%s", c.ID, errors.Join(errs...))
		}
	}
	if n == 0 {
		t.Fatal("no reproducible case to check")
	}
	// No docs directory without a case.
	entries, err := os.ReadDir(testDocsRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !slices.ContainsFunc(cases, func(c *Case) bool { return c.ID == e.Name() && c.Reproducible }) {
			t.Errorf("docs/gallery/%s has no reproducible gallery case", e.Name())
		}
	}
}

// copyTree copies src to dst (files only, created as needed).
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

const railway = "railway-2025-10-28"

// railwayCopy copies the Railway case and its docs into a temp dir, applies
// edit to the copied case directory and returns the loaded case and docs.
func railwayCopy(t *testing.T, edit func(caseDir, docsDir string)) (*Case, *Docs) {
	t.Helper()
	tmp := t.TempDir()
	caseDir, docsDir := filepath.Join(tmp, "gallery", railway), filepath.Join(tmp, "docs", railway)
	copyTree(t, filepath.Join(testGalleryRoot, railway), caseDir)
	copyTree(t, filepath.Join(testDocsRoot, railway), docsDir)
	if edit != nil {
		edit(caseDir, docsDir)
	}
	c, err := LoadCase(caseDir)
	if err != nil {
		t.Fatal(err)
	}
	d, err := LoadDocs(docsDir)
	if err != nil {
		t.Fatal(err)
	}
	return c, d
}

func rewrite(t *testing.T, path string, f func(string) string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := f(string(b))
	if out == string(b) {
		t.Fatalf("edit of %s changed nothing", path)
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}

// G-AC5 (negative, RED first): proofs from another case, from an older
// migration, with another budget, or tampered do not pass.
func TestGalleryProofProvenance_Rejects(t *testing.T) {
	if errs := VerifyProvenance(railwayCopy(t, nil)); len(errs) > 0 {
		t.Fatalf("unmodified copy rejected:\n%s", errors.Join(errs...))
	}
	for _, tc := range []struct {
		name string
		load func(t *testing.T) (*Case, *Docs)
		want []string // every substring must appear in the joined errors
	}{
		{"proof from another case", func(t *testing.T) (*Case, *Docs) {
			c, err := LoadCase(writeCase(t, validCaseYAML, baseFiles...))
			if err != nil {
				t.Fatal(err)
			}
			_, d := railwayCopy(t, nil)
			return c, d
		}, []string{"provenance is for case " + railway, "V1__incident.sql"}},
		{"older migration", func(t *testing.T) (*Case, *Docs) {
			return railwayCopy(t, func(caseDir, _ string) {
				rewrite(t, filepath.Join(caseDir, "V1__incident.sql"), func(s string) string {
					return strings.Replace(s, "(source_ref, request_key)", "(source_ref)", 1)
				})
			})
		}, []string{"incident: proof file V1__incident.sql", "provenance hash of V1__incident.sql"}},
		{"another budget", func(t *testing.T) (*Case, *Docs) {
			return railwayCopy(t, func(caseDir, _ string) {
				rewrite(t, filepath.Join(caseDir, "case.yaml"), func(s string) string {
					return strings.Replace(s, "budget_ms: 200", "budget_ms: 300", 1)
				})
			})
		}, []string{"budget", "300"}},
		{"another template", func(t *testing.T) (*Case, *Docs) {
			return railwayCopy(t, func(caseDir, _ string) {
				rewrite(t, filepath.Join(caseDir, "case.yaml"), func(s string) string {
					return strings.Replace(s, "rows: 1000000", "rows: 2000000", 1)
				})
			})
		}, []string{"recipe"}},
		{"tampered proof", func(t *testing.T) (*Case, *Docs) {
			return railwayCopy(t, func(_, docsDir string) {
				rewrite(t, filepath.Join(docsDir, "proofs", "incident.json"), func(s string) string {
					return strings.Replace(s, `"verdict": "red"`, `"verdict": "green"`, 1)
				})
			})
		}, []string{"incident"}},
		{"manifest swapped between variants", func(t *testing.T) (*Case, *Docs) {
			c, d := railwayCopy(t, nil)
			p := d.Provenance
			p.Variants = map[string]VariantProvenance{VarIncident: p.Variants[VarFixed], VarFixed: p.Variants[VarIncident]}
			d.Provenance = p
			return c, d
		}, []string{"manifest"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := VerifyProvenance(tc.load(t))
			if len(errs) == 0 {
				t.Fatal("provenance accepted")
			}
			got := errors.Join(errs...).Error()
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("errors do not mention %q:\n%s", w, got)
				}
			}
		})
	}
}

// The Railway page states what the spec requires of a page.
func TestGalleryPage_Content(t *testing.T) {
	c, d := railwayCopy(t, nil)
	page, err := RenderPage(c, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"title: ", c.Source.URL, "published 2025-10-28", "checked 2026-12-02",
		"According to the incident report", "## What we reproduced", "## What we did not reproduce",
		"## Our scale and theirs", "1,000,000", "not production",
		"**red**", "**green**", "ATK-005b", "public.events", " ms", "budget 200 ms",
		"```sql\n-- As in the incident report", "CREATE INDEX CONCURRENTLY",
		"docs/gallery/" + railway + "/proofs/incident.json", "docs/gallery/" + railway + "/proofs/fixed.json",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page does not contain %q", want)
		}
	}
	if bytes.Contains([]byte(page), []byte("<no value>")) {
		t.Error("page has an unfilled template value")
	}
}

// A page-only case gets a page with why_not and no proof section.
func TestGalleryPage_PageOnly(t *testing.T) {
	yaml := `id: demo-2025-01-02
title: Needs a replica
source: {url: https://example.com/postmortem, published: 2025-01-02, checked: 2026-12-01}
summary: According to the report, a replica fell behind.
why_not: needs a streaming replica
files: [case.yaml]
reproducible: false
`
	c, err := LoadCase(writeCase(t, yaml))
	if err != nil {
		t.Fatal(err)
	}
	page, err := RenderPage(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Needs a replica", "needs a streaming replica", "https://example.com/postmortem"} {
		if !strings.Contains(page, want) {
			t.Errorf("page does not contain %q", want)
		}
	}
	if strings.Contains(page, "proofs/incident.json") {
		t.Error("page-only case links a proof")
	}
	if _, err := RenderPage(railwayCase(t), nil); err == nil {
		t.Error("reproducible case rendered without docs")
	}
}

func railwayCase(t *testing.T) *Case {
	c, err := LoadCase(filepath.Join(testGalleryRoot, railway))
	if err != nil {
		t.Fatal(err)
	}
	return c
}
