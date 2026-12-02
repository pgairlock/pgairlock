// Command docsgen writes the generated reference pages of the docs site from
// the code, so they cannot drift from it:
//
//   - cli/: every command and flag of the cobra tree, the exit codes of
//     internal/envelope and the envelope shape from schema/envelope.v1.json;
//   - mcp/: every MCP tool with its input schema, read from the server;
//   - rules/ and attacks/: one page per registered lint rule and attack, from
//     the registry package's doc.md, bad.sql and good.sql;
//   - sources/: one page per migration source (--from), from the adapter
//     package's doc comment, its testdata/README.md and the --from flags.
//
// The pages are committed. TestReferenceFresh fails when they differ from
// what this command writes, and -check does the same from the command line:
//
//	go run ./cmd/docsgen          # rewrite docs/site/src/content/docs/reference/{cli,mcp,rules,attacks,sources}
//	go run ./cmd/docsgen -check   # exit 1 when a committed page is stale, missing or extra
//
// Only the directories listed in managedDirs are owned by this command; other
// pages under reference/ are left alone.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const defaultOut = "docs/site/src/content/docs/reference"

// managedDirs are the reference subdirectories docsgen owns.
var managedDirs = []string{"attacks", "cli", "mcp", "rules", "sources"}

// legacyFiles were written by earlier versions of docsgen; they are removed.
var legacyFiles = []string{"cli.md", "mcp-tools.md"}

func main() {
	root := flag.String("root", ".", "repository root")
	out := flag.String("out", defaultOut, "output directory, relative to -root unless absolute")
	check := flag.Bool("check", false, "compare the committed pages with the generated ones instead of writing; exit 1 on any difference")
	flag.Parse()
	dir := *out
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(*root, dir)
	}
	pages, err := generate(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "docsgen:", err)
		os.Exit(1)
	}
	if *check {
		problems, err := compare(dir, pages)
		if err != nil {
			fmt.Fprintln(os.Stderr, "docsgen:", err)
			os.Exit(1)
		}
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, "docsgen:", p)
		}
		if len(problems) > 0 {
			fmt.Fprintln(os.Stderr, "docsgen: the reference pages are stale; run go run ./cmd/docsgen and commit the result")
			os.Exit(1)
		}
		fmt.Printf("docsgen: %d reference pages are up to date\n", len(pages))
		return
	}
	if err := write(dir, pages); err != nil {
		fmt.Fprintln(os.Stderr, "docsgen:", err)
		os.Exit(1)
	}
	fmt.Printf("docsgen: wrote %d reference pages to %s\n", len(pages), dir)
}

// generate returns every generated page, keyed by its slash-separated path
// relative to the reference directory. root is the repository root.
func generate(root string) (map[string]string, error) {
	pages := map[string]string{}
	add := func(gen func(string) (map[string]string, error)) error {
		m, err := gen(root)
		if err != nil {
			return err
		}
		for k, v := range m {
			if _, dup := pages[k]; dup {
				return fmt.Errorf("page %s generated twice", k)
			}
			pages[k] = v
		}
		return nil
	}
	for _, gen := range []func(string) (map[string]string, error){cliPages, mcpPages, registryPages, sourcePages} {
		if err := add(gen); err != nil {
			return nil, err
		}
	}
	for k := range pages {
		if !slices.Contains(managedDirs, strings.SplitN(k, "/", 2)[0]) {
			return nil, fmt.Errorf("page %s is outside the managed directories", k)
		}
	}
	return pages, nil
}

// write replaces the managed directories under dir with pages.
func write(dir string, pages map[string]string) error {
	for _, d := range managedDirs {
		if err := os.RemoveAll(filepath.Join(dir, d)); err != nil {
			return err
		}
	}
	for _, f := range legacyFiles {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for name, body := range pages {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// compare lists every page under the managed directories of dir that is
// missing, stale or not generated, sorted.
func compare(dir string, pages map[string]string) ([]string, error) {
	var problems []string
	for name, body := range pages {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		switch {
		case os.IsNotExist(err):
			problems = append(problems, name+": missing")
		case err != nil:
			return nil, err
		case !bytes.Equal(got, []byte(body)):
			problems = append(problems, name+": stale\n"+firstDiff(string(got), body))
		}
	}
	for _, d := range managedDirs {
		err := filepath.WalkDir(filepath.Join(dir, d), func(p string, e os.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return filepath.SkipDir
			}
			if err != nil || e.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			if _, ok := pages[filepath.ToSlash(rel)]; !ok {
				problems = append(problems, filepath.ToSlash(rel)+": not generated (remove it)")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, f := range legacyFiles {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			problems = append(problems, f+": replaced by a generated directory (remove it)")
		}
	}
	slices.Sort(problems)
	return problems, nil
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
			return fmt.Sprintf("  line %d:\n    committed: %s\n    generated: %s", i+1, gl, wl)
		}
	}
	return ""
}
