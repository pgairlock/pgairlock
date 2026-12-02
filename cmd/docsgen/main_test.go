package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
)

// Paths from this package directory to the repository root and the
// committed reference pages.
var (
	testRoot = filepath.Join("..", "..")
	testRef  = filepath.Join(testRoot, "docs", "site", "src", "content", "docs", "reference")
)

func generated(t *testing.T) map[string]string {
	t.Helper()
	pages, err := generate(testRoot)
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// The committed reference pages are exactly what docsgen writes: no stale,
// missing or extra page (run go run ./cmd/docsgen to fix).
func TestReferenceFresh(t *testing.T) {
	problems, err := compare(testRef, generated(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
	if len(problems) > 0 {
		t.Log("regenerate with: go run ./cmd/docsgen")
	}
}

// referenceGaps lists every command, flag, MCP tool, lint rule, attack and
// migration source that has no page in the reference directory ref.
func referenceGaps(t *testing.T, ref string) []string {
	t.Helper()
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(ref, filepath.FromSlash(rel)))
		if err != nil {
			return ""
		}
		return string(b)
	}
	var gaps []string
	tree := cliRoot()
	if idx := read("cli/index.md"); idx == "" {
		gaps = append(gaps, "cli/index.md: no CLI index page")
	} else {
		for _, f := range visible(tree.LocalFlags()) {
			if !strings.Contains(idx, "`--"+f.Name+"`") {
				gaps = append(gaps, "global flag --"+f.Name+" is not on cli/index.md")
			}
		}
	}
	var walk func(c *cobra.Command, page, pageName string)
	walk = func(c *cobra.Command, page, pageName string) {
		if !strings.Contains(page, c.CommandPath()) {
			gaps = append(gaps, "command `"+c.CommandPath()+"` has no section on "+pageName)
			return
		}
		for _, f := range visible(c.LocalFlags()) {
			if !regexp.MustCompile("`--" + regexp.QuoteMeta(f.Name) + "`").MatchString(page) {
				gaps = append(gaps, "flag --"+f.Name+" of `"+c.CommandPath()+"` is not on "+pageName)
			}
		}
		for _, s := range c.Commands() {
			if documented(s) {
				walk(s, page, pageName)
			}
		}
	}
	for _, c := range topCommands(tree) {
		name := "cli/" + c.Name() + ".md"
		page := read(name)
		if page == "" {
			gaps = append(gaps, "command `"+c.CommandPath()+"` has no page "+name)
			continue
		}
		walk(c, page, name)
	}
	tools, _, err := mcpTools()
	if err != nil {
		t.Fatal(err)
	}
	if read("mcp/index.md") == "" {
		gaps = append(gaps, "mcp/index.md: no MCP index page")
	}
	for _, tool := range tools {
		if !strings.Contains(read("mcp/"+toolSlug(tool.Name)+".md"), "title: \""+tool.Name+"\"") {
			gaps = append(gaps, "MCP tool "+tool.Name+" has no page")
		}
	}
	for _, r := range lint.Rules() {
		if !strings.Contains(read("rules/"+strings.ToLower(r.ID())+".md"), "`"+r.ID()+"`") {
			gaps = append(gaps, "lint rule "+r.ID()+" has no page")
		}
	}
	for _, a := range attack.All() {
		if !strings.Contains(read("attacks/"+strings.ToLower(a.ID())+".md"), "`"+a.ID()+"`") {
			gaps = append(gaps, "attack "+a.ID()+" has no page")
		}
	}
	for _, tool := range migsource.Tools() {
		if !strings.Contains(read("sources/"+tool+".md"), "--from "+tool) {
			gaps = append(gaps, "migration source "+tool+" has no page")
		}
	}
	return gaps
}

// Issue #261: every command, flag, MCP tool, lint rule, attack and migration
// source has a committed page (pattern of internal/cli/skill_refs_test.go).
func TestReferenceComplete(t *testing.T) {
	for _, g := range referenceGaps(t, testRef) {
		t.Error(g)
	}
}

// The completeness check reports what is missing (RED for the check itself):
// an empty directory lacks everything, and removing one page or one flag is
// caught.
func TestReferenceCompleteRejectsGaps(t *testing.T) {
	empty := referenceGaps(t, t.TempDir())
	for _, want := range []string{"command `pgairlock lint` has no page", "MCP tool propose_change has no page",
		"lint rule PGA001 has no page", "attack ATK-001 has no page", "migration source flyway has no page"} {
		if !containsPrefix(empty, want) {
			t.Errorf("empty reference: no gap %q in %q", want, empty)
		}
	}
	dir := t.TempDir()
	if err := write(dir, generated(t)); err != nil {
		t.Fatal(err)
	}
	if gaps := referenceGaps(t, dir); len(gaps) != 0 {
		t.Fatalf("generated reference has gaps: %q", gaps)
	}
	lintPage := filepath.Join(dir, "cli", "lint.md")
	b, _ := os.ReadFile(lintPage)
	if err := os.WriteFile(lintPage, []byte(strings.ReplaceAll(string(b), "`--tool-version`", "`--version-of-tool`")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "sources", "prisma.md")); err != nil {
		t.Fatal(err)
	}
	gaps := referenceGaps(t, dir)
	for _, want := range []string{"flag --tool-version of `pgairlock lint` is not on cli/lint.md", "migration source prisma has no page"} {
		if !containsPrefix(gaps, want) {
			t.Errorf("no gap %q in %q", want, gaps)
		}
	}
}

func containsPrefix(list []string, p string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// -check reports stale, missing and extra pages.
func TestCompareReportsDrift(t *testing.T) {
	pages := generated(t)
	dir := t.TempDir()
	if err := write(dir, pages); err != nil {
		t.Fatal(err)
	}
	if p, err := compare(dir, pages); err != nil || len(p) != 0 {
		t.Fatalf("fresh output reported: %q %v", p, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "rules", "pga001.md"), []byte("edited\n"), 0o644)
	_ = os.Remove(filepath.Join(dir, "attacks", "atk-001.md"))
	_ = os.WriteFile(filepath.Join(dir, "cli", "gone.md"), []byte("x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "mcp-tools.md"), []byte("x\n"), 0o644)
	p, err := compare(dir, pages)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(p, "\n")
	for _, want := range []string{"rules/pga001.md: stale", "attacks/atk-001.md: missing", "cli/gone.md: not generated", "mcp-tools.md: replaced"} {
		if !strings.Contains(joined, want) {
			t.Errorf("compare does not report %q:\n%s", want, joined)
		}
	}
	// write removes extra and legacy files in the managed directories only.
	_ = os.WriteFile(filepath.Join(dir, "handwritten.md"), []byte("x\n"), 0o644)
	if err := write(dir, pages); err != nil {
		t.Fatal(err)
	}
	if p, _ := compare(dir, pages); len(p) != 0 {
		t.Errorf("after write: %q", p)
	}
	if _, err := os.Stat(filepath.Join(dir, "handwritten.md")); err != nil {
		t.Error("write removed a page outside the managed directories")
	}
}

// Every page has frontmatter and the banner; rule and attack pages inline
// their fixtures; aliases are neutral; the MCP reference lists no forbidden tool.
func TestGeneratedContent(t *testing.T) {
	pages := generated(t)
	for name, body := range pages {
		if !strings.HasPrefix(body, "---\ntitle: ") || !strings.Contains(body, "Generated by cmd/docsgen") {
			t.Errorf("%s: missing frontmatter or banner", name)
		}
		if strings.Contains(body, "-style alias") {
			t.Errorf("%s: aliases must be shown neutrally", name)
		}
	}
	for _, r := range lint.Rules() {
		p := pages["rules/"+strings.ToLower(r.ID())+".md"]
		for _, w := range []string{"## Bad example", "## Good example", "```sql", "## Fix"} {
			if !strings.Contains(p, w) {
				t.Errorf("rule %s page lacks %q", r.ID(), w)
			}
		}
	}
	for _, a := range attack.All() {
		p := pages["attacks/"+strings.ToLower(a.ID())+".md"]
		for _, w := range []string{"## Bad example", "## Good example", "Invariant"} {
			if !strings.Contains(p, w) {
				t.Errorf("attack %s page lacks %q", a.ID(), w)
			}
		}
	}
	idx := pages["cli/index.md"]
	for _, w := range []string{"## Exit codes", "| 4 |", "`policy_refused`", "## JSON envelope", "`diagnostics.request_id`", "`error.code`"} {
		if !strings.Contains(idx, w) {
			t.Errorf("cli/index.md lacks %q", w)
		}
	}
	if !strings.Contains(pages["cli/lint.md"], "--from TOOL --dir DIR") {
		t.Error("cli/lint.md lacks the usage line")
	}
	mcpIdx := pages["mcp/index.md"]
	if !strings.Contains(mcpIdx, "## What an agent cannot do") {
		t.Error("mcp/index.md lacks the propose-only section")
	}
	for name := range pages {
		if strings.HasPrefix(name, "mcp/") && forbiddenTool.MatchString(strings.TrimSuffix(strings.TrimPrefix(name, "mcp/"), ".md")) {
			t.Errorf("MCP reference documents a forbidden tool %s", name)
		}
	}
	if p := pages["mcp/propose-change.md"]; !strings.Contains(p, "## Input") || !strings.Contains(p, "| Field |") {
		t.Error("mcp/propose-change.md lacks the input table")
	}
	for _, tool := range migsource.Tools() {
		p := pages["sources/"+tool+".md"]
		for _, w := range append([]string{"## Flags", "`--from`", "`--tool-version`", "## How the behaviour was checked"}, prefixed("## ", requiredSourceSections)...) {
			if !strings.Contains(p, w) {
				t.Errorf("sources/%s.md lacks %q", tool, w)
			}
		}
		if (tool == "prisma") != strings.Contains(p, "`--prisma-parse`") {
			t.Errorf("sources/%s.md: --prisma-parse belongs on the prisma page only", tool)
		}
	}
}

func prefixed(p string, ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = p + s
	}
	return out
}

// An adapter whose package doc lacks a required section fails generation, so
// the page cannot silently lose its facts.
func TestPackageDocNeedsSections(t *testing.T) {
	dir := t.TempDir()
	src := "// Package x reads things.\n//\n// # Supported versions\n//\n// 1.x.\n//\n// # Layout\n//\n// A `<dir>` of files.\npackage x\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := packageDocMarkdown(dir)
	if err == nil || !strings.Contains(err.Error(), "# Transactions, # Refused") {
		t.Fatalf("err = %v, want the missing sections named", err)
	}
	full := strings.Replace(src, "package x", "//\n// # Transactions\n//\n// One.\n//\n// # Refused\n//\n//   - a | b <c>\npackage x", 1)
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(full), 0o644); err != nil {
		t.Fatal(err)
	}
	md, err := packageDocMarkdown(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"## Layout\n", "A `<dir>` of files.", "- a \\| b &lt;c&gt;"} {
		if !strings.Contains(md, w) {
			t.Errorf("markdown lacks %q:\n%s", w, md)
		}
	}
}
