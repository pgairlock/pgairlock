package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/attack"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/catalog" // register attacks
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules" // register rules
)

var (
	firstHeading = regexp.MustCompile(`(?m)\A#\s+(.+)\n`)
	// Trailing lines that point at bad.sql / good.sql are replaced by the inlined examples.
	fixtureRefs = regexp.MustCompile(`(?m)^(## Examples\s*\n)?.*\bbad\.sql\b.*\bgood\.sql\b.*\n?`)
	// Rule aliases are shown neutrally as alternative names.
	aliasLine = regexp.MustCompile(`(?m)^[A-Za-z]+-style alias: `)
)

func registryPages(string) (map[string]string, error) {
	pages := map[string]string{}
	for i, r := range lint.Rules() {
		f := r.Fixtures()
		meta := [][]string{{"ID", code(r.ID())}, {"Rule version", code(r.Version())}}
		meta = append(meta, []string{"Source", fmt.Sprintf("[`pkg/engine/lint/rules/%s`](%spkg/engine/lint/rules/%s)", strings.ToLower(r.ID()), repoTree, strings.ToLower(r.ID()))})
		pages["rules/"+strings.ToLower(r.ID())+".md"] = registryPage(r.ID(), i+1, meta, f.Doc, f.Bad, f.Good)
	}
	for i, a := range attack.All() {
		f := a.Fixtures()
		pkg := strings.ReplaceAll(strings.ToLower(a.ID()), "-", "")
		meta := [][]string{{"ID", code(a.ID())}, {"Source", fmt.Sprintf("[`pkg/engine/attack/%s`](%spkg/engine/attack/%s)", pkg, repoTree, pkg)}}
		pages["attacks/"+strings.ToLower(a.ID())+".md"] = registryPage(a.ID(), i+1, meta, f.Doc, f.Bad, f.Good)
	}
	return pages, nil
}

func registryPage(id string, order int, meta [][]string, docMD, bad, good string) string {
	doc := strings.TrimSpace(docMD) + "\n"
	title := id
	if m := firstHeading.FindStringSubmatch(doc); m != nil {
		title = strings.TrimSpace(m[1])
		doc = doc[len(m[0]):]
	}
	doc = strings.TrimSpace(fixtureRefs.ReplaceAllString(doc, "")) + "\n"
	doc = aliasLine.ReplaceAllString(doc, "Alias: ")
	var b strings.Builder
	b.WriteString(frontmatter(title, "Reference for "+id+", generated from its registry package.", order))
	b.WriteString(banner)
	b.WriteString(table([]string{"Property", "Value"}, meta) + "\n")
	b.WriteString(doc)
	b.WriteString("\n## Bad example\n\n")
	b.WriteString(fence("sql", bad))
	b.WriteString("\n## Good example\n\n")
	b.WriteString(fence("sql", good))
	return b.String()
}
