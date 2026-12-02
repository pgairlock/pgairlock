package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/doc/comment"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/pgairlock/pgairlock/internal/migsource"
)

const modulePath = "github.com/pgairlock/pgairlock/"

// requiredSourceSections are the headings every adapter's package doc must
// have; the page is built from them, so a missing one fails generation.
var requiredSourceSections = []string{"Supported versions", "Layout", "Transactions", "Refused"}

func sourcePages(root string) (map[string]string, error) {
	tree := cliRoot()
	pages := map[string]string{}
	for i, tool := range migsource.Tools() {
		pkg := reflect.TypeOf(migsource.Adapters[tool]).PkgPath()
		rel, ok := strings.CutPrefix(pkg, modulePath)
		if !ok {
			return nil, fmt.Errorf("adapter %s lives outside the module (%s)", tool, pkg)
		}
		dir := filepath.Join(root, filepath.FromSlash(rel))
		body, err := packageDocMarkdown(dir)
		if err != nil {
			return nil, fmt.Errorf("adapter %s: %w", tool, err)
		}
		var b strings.Builder
		b.WriteString(frontmatter(titleCase(tool), "How pgairlock reads and runs "+tool+" migrations (--from "+tool+"), generated from the adapter.", i+1))
		b.WriteString(banner)
		fmt.Fprintf(&b, "Generated from the package documentation of [`%s`](%s%s). Use it with `--from %s --dir DIR`.\n\n", rel, repoTree, rel, tool)
		b.WriteString(body)
		b.WriteString("\n## Flags\n\n")
		b.WriteString(sourceFlags(tree, tool))
		readme, err := os.ReadFile(filepath.Join(dir, "testdata", "README.md"))
		switch {
		case err == nil:
			text := strings.TrimSpace(string(readme)) + "\n"
			if m := firstHeading.FindStringSubmatch(text); m != nil {
				text = strings.TrimSpace(text[len(m[0]):]) + "\n"
			}
			fmt.Fprintf(&b, "\n## How the behaviour was checked\n\nFrom [`%s/testdata/README.md`](%s%s/testdata/README.md), the fixtures the adapter's tests run:\n\n%s", rel, repoBlob, rel, demoteHeadings(text))
		case !errors.Is(err, os.ErrNotExist):
			return nil, err
		}
		pages["sources/"+tool+".md"] = b.String()
	}
	return pages, nil
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

var mdHeading = regexp.MustCompile(`(?m)^(#{1,5}) `)

// demoteHeadings moves Markdown headings two levels down so an included file
// nests under the page's own section.
func demoteHeadings(s string) string {
	return mdHeading.ReplaceAllString(s, "$1## ")
}

// packageDocMarkdown reads the package doc comment of the Go package in dir
// and renders it as Markdown with "##" section headings. Text is passed
// through as written (backticks are code spans); characters that would turn
// into HTML or table syntax outside code spans are escaped.
func packageDocMarkdown(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var text string
	fset := token.NewFileSet()
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, parser.ParseComments|parser.PackageClauseOnly)
		if err != nil {
			return "", err
		}
		if f.Doc != nil {
			if text != "" {
				return "", fmt.Errorf("%s: more than one file has a package doc comment", dir)
			}
			text = docText(f.Doc)
		}
	}
	if text == "" {
		return "", fmt.Errorf("%s: no package doc comment", dir)
	}
	var p comment.Parser
	d := p.Parse(text)
	var b strings.Builder
	var headings []string
	for i, blk := range d.Content {
		if i > 0 {
			b.WriteString("\n")
		}
		switch x := blk.(type) {
		case *comment.Heading:
			h := plain(x.Text)
			headings = append(headings, h)
			b.WriteString("## " + h + "\n")
		case *comment.Paragraph:
			b.WriteString(para(plain(x.Text)) + "\n")
		case *comment.List:
			for _, item := range x.Items {
				var parts []string
				for _, c := range item.Content {
					if para, ok := c.(*comment.Paragraph); ok {
						parts = append(parts, escapeMD(plain(para.Text), false))
					}
				}
				marker := "-"
				if item.Number != "" {
					marker = item.Number + "."
				}
				b.WriteString(marker + " " + strings.Join(parts, " ") + "\n")
			}
		case *comment.Code:
			b.WriteString(fence("text", x.Text))
		}
	}
	var missing []string
	for _, h := range requiredSourceSections {
		if !slices.Contains(headings, h) {
			missing = append(missing, "# "+h)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("%s: the package doc comment lacks the section(s) %s, which the generated page needs", dir, strings.Join(missing, ", "))
	}
	return b.String(), nil
}

func docText(g *ast.CommentGroup) string { return g.Text() }

// plain flattens doc comment text to a string (links keep their text).
func plain(ts []comment.Text) string {
	var b strings.Builder
	for _, t := range ts {
		switch x := t.(type) {
		case comment.Plain:
			b.WriteString(string(x))
		case comment.Italic:
			b.WriteString(string(x))
		case *comment.Link:
			b.WriteString(plain(x.Text))
		case *comment.DocLink:
			b.WriteString(plain(x.Text))
		}
	}
	return b.String()
}

// sourceFlags documents the --from flags: the ones every tool takes (usage
// "with --from: …") and the ones only this tool takes ("with --from <tool>: …"),
// read from the commands that have --from.
func sourceFlags(tree *cobra.Command, tool string) string {
	var cmds []string
	var flags []*pflag.Flag
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if f := c.Flags().Lookup("from"); f != nil && documented(c) {
			cmds = append(cmds, fmt.Sprintf("[%s](%s)", code(c.CommandPath()), pageLink("reference/cli/"+strings.Fields(c.CommandPath())[1])))
			if flags == nil {
				for _, f := range visible(c.LocalFlags()) {
					if isSourceFlag(f, tool) {
						flags = append(flags, f)
					}
				}
			}
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(tree)
	var rows [][]string
	for _, f := range flags {
		rows = append(rows, []string{flagName(f), code(f.Value.Type()), flagDefault(f), inline(f.Usage)})
	}
	return "Commands that read a migrations directory: " + strings.Join(cmds, ", ") + ".\n\n" +
		table([]string{"Flag", "Type", "Default", "Description"}, rows)
}

// isSourceFlag reports whether f selects or configures a migration source for
// tool.
func isSourceFlag(f *pflag.Flag, tool string) bool {
	return f.Name == "from" || strings.HasPrefix(f.Usage, "with --from:") || strings.HasPrefix(f.Usage, "with --from "+tool+":")
}
