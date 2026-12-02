package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Issue #263: every internal link in README.md, docs/ and the site resolves.
func TestRepoDocsLinks(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := Docs(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 10 || !slices.Contains(files, "docs/site/src/content/docs/quickstart.md") {
		t.Fatalf("Docs found too few files: %q", files)
	}
	broken, _, err := CheckAll(root, files)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range broken {
		t.Error(b)
	}
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// A planted broken link of every kind is reported; the working links next
// to it are not (RED for the checker itself).
func TestCheckerCatchesPlantedBrokenLinks(t *testing.T) {
	root := writeTree(t, map[string]string{
		"README.md": "# Title\n\n## Install it\n\n" +
			"[ok](docs/guide.md) [ok](docs/guide.md#first-steps) [ok](#install-it) [ok](https://github.com/pgairlock/pgairlock/blob/main/docs/guide.md#first-steps)\n" +
			"[ok](https://github.com/pgairlock/pgairlock/tree/main/docs/) [ok](go.mod#L3) [ok](https://example.com/x) [ok](http://127.0.0.1:8080/console/)\n" +
			"[![badge](docs/missing-badge.svg)](https://example.com/ci)\n" +
			"[broken file](docs/missing.md)\n" +
			"[broken anchor](docs/guide.md#no-such-heading)\n" +
			"[broken self](#no-such-section)\n" +
			"[broken repo](https://github.com/pgairlock/pgairlock/blob/main/docs/gone.md)\n" +
			"`[not a link](docs/in-code.md)`\n\n" +
			"```md\n[not a link](docs/in-fence.md)\n```\n\n<!-- [not a link](docs/in-comment.md) -->\n",
		"go.mod":                       "module x\n",
		"docs/guide.md":                "# Guide\n\n## First steps\n\n[ok](../README.md#title) [broken](../nothing.md)\n",
		"docs/site/public/favicon.svg": "<svg/>",
		"docs/site/src/content/docs/index.mdx": "---\ntitle: Home\n---\n\n" +
			"<LinkCard href=\"/pgairlock/quickstart/\" />\n<LinkCard href=\"/pgairlock/nowhere/\" />\n",
		"docs/site/src/content/docs/quickstart.md": "---\ntitle: Quickstart\n---\n\n## 1. Install `it`\n\n" +
			"[ok](/pgairlock/reference/cli/#exit-codes) [ok](#1-install-it) [ok](/pgairlock/favicon.svg) [ok](https://pgairlock.github.io/pgairlock/quickstart/)\n" +
			"[ok](gallery/) [broken](/pgairlock/reference/cli/#no-anchor) [broken](/pgairlock/reference/cli) [broken](/pgairlock/missing/)\n",
		"docs/site/src/content/docs/reference/cli/index.md": "---\ntitle: CLI\n---\n\n## Exit codes\n",
		"docs/site/src/content/docs/quickstart/gallery.md":  "---\ntitle: nested\n---\n",
	})
	files, err := Docs(root)
	if err != nil {
		t.Fatal(err)
	}
	broken, external, err := CheckAll(root, files)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"README.md:7: docs/missing-badge.svg: no such file or directory docs/missing-badge.svg",
		"README.md:8: docs/missing.md: no such file or directory docs/missing.md",
		"README.md:9: docs/guide.md#no-such-heading: no heading #no-such-heading in docs/guide.md",
		"README.md:10: #no-such-section: no heading #no-such-section in README.md",
		"README.md:11: https://github.com/pgairlock/pgairlock/blob/main/docs/gone.md: no such file or directory docs/gone.md",
		"docs/guide.md:5: ../nothing.md: no such file or directory nothing.md",
		"docs/site/src/content/docs/index.mdx:6: /pgairlock/nowhere/: no site page /pgairlock/nowhere/",
		"docs/site/src/content/docs/quickstart.md:8: /pgairlock/reference/cli/#no-anchor: no heading #no-anchor",
		"docs/site/src/content/docs/quickstart.md:8: /pgairlock/reference/cli: no site page or public file",
		"docs/site/src/content/docs/quickstart.md:8: /pgairlock/missing/: no site page /pgairlock/missing/",
	}
	if len(broken) != len(want) {
		t.Errorf("got %d broken links, want %d:\n%s", len(broken), len(want), strings.Join(broken, "\n"))
	}
	for _, w := range want {
		if !slices.ContainsFunc(broken, func(b string) bool { return strings.HasPrefix(b, w) }) {
			t.Errorf("not reported: %s\ngot:\n%s", w, strings.Join(broken, "\n"))
		}
	}
	var ext []string
	for _, l := range external {
		ext = append(ext, l.Target)
	}
	if !slices.Equal(ext, []string{"https://example.com/x", "https://example.com/ci"}) {
		t.Errorf("external links %q", ext)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Limitations in v0.2.0":            "limitations-in-v020",
		"1. Install `it`":                  "1-install-it",
		"`pgairlock admin team create`":    "pgairlock-admin-team-create",
		"What an agent cannot do":          "what-an-agent-cannot-do",
		"Our scale and theirs":             "our-scale-and-theirs",
		"The incident's migration: red":    "the-incidents-migration-red",
		"[Link](x) and <code>html</code>!": "link-and-html",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	a := Anchors("# A\n\n## Dup\n\n## Dup\n\n```\n## Not\n```\n<a id=\"custom\"></a>\n")
	for _, k := range []string{"a", "dup", "dup-1", "custom"} {
		if !a[k] {
			t.Errorf("anchor %q missing in %v", k, a)
		}
	}
	if a["not"] {
		t.Error("heading inside a fence counted")
	}
}
