package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/pgairlock/pgairlock/internal/cli"
	"github.com/pgairlock/pgairlock/internal/envelope"
)

// cliRoot is the command tree with deterministic dependencies: no
// environment, a fixed user and version, so defaults never leak the machine.
func cliRoot() *cobra.Command {
	return cli.Root(cli.Deps{Stdout: io.Discard, Stderr: io.Discard, OSUser: "docs", Version: "docs",
		Getenv: func(string) string { return "" }})
}

// documented reports whether a command gets reference documentation.
func documented(c *cobra.Command) bool {
	return c.IsAvailableCommand() && c.Name() != "help"
}

// topCommands are the documented top-level commands, in cobra's order.
func topCommands(root *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	for _, c := range root.Commands() {
		if documented(c) {
			out = append(out, c)
		}
	}
	return out
}

func cliPages(root string) (map[string]string, error) {
	tree := cliRoot()
	pages := map[string]string{}
	idx, err := cliIndex(root, tree)
	if err != nil {
		return nil, err
	}
	pages["cli/index.md"] = idx
	for i, c := range topCommands(tree) {
		pages["cli/"+c.Name()+".md"] = commandPage(c, i+1)
	}
	return pages, nil
}

func cliIndex(root string, tree *cobra.Command) (string, error) {
	var b strings.Builder
	b.WriteString(frontmatter("CLI", "Every pgairlock command, its exit codes and the JSON envelope, generated from the CLI.", 0))
	b.WriteString(banner)
	b.WriteString("Generated from the command tree in `internal/cli`, the exit codes in `internal/envelope` and `schema/envelope.v1.json`.\n\n")
	b.WriteString("## Commands\n\n")
	var rows [][]string
	for _, c := range topCommands(tree) {
		rows = append(rows, []string{fmt.Sprintf("[%s](%s)", code(c.CommandPath()), pageLink("reference/cli/"+c.Name())), inline(c.Short)})
	}
	b.WriteString(table([]string{"Command", "What it does"}, rows))
	b.WriteString("\n## Global flags\n\n")
	b.WriteString(flagTable(tree.LocalFlags()))

	b.WriteString("\n## Exit codes\n\n")
	b.WriteString("Commands that print a result exit with the proof's verdict or the error's code. An error code without a mapping exits 5.\n\n")
	byExit := map[int][]string{}
	for _, c := range envelope.ErrorCodes() {
		e := envelope.ExitCodeForError(c)
		byExit[e] = append(byExit[e], code(c))
	}
	rows = nil
	for _, d := range envelope.ExitCodeDocs {
		codes := strings.Join(byExit[d.Code], ", ")
		if codes == "" {
			codes = "none"
		}
		rows = append(rows, []string{fmt.Sprint(d.Code), inline(d.Meaning), codes})
	}
	b.WriteString(table([]string{"Exit code", "Meaning", "Error codes (`error.code`)"}, rows))

	b.WriteString("\n## JSON envelope\n\n")
	env, err := os.ReadFile(filepath.Join(root, "schema", "envelope.v1.json"))
	if err != nil {
		return "", err
	}
	var s schemaNode
	if err := json.Unmarshal(env, &s); err != nil {
		return "", fmt.Errorf("schema/envelope.v1.json: %w", err)
	}
	b.WriteString("`--json` (and `--format json` on `lint`) prints one envelope, the same shape REST and MCP return. " + para(s.Description) + "\n\n")
	b.WriteString(schemaTable(&s))
	return b.String(), nil
}

// commandPage documents c and every documented subcommand below it.
func commandPage(c *cobra.Command, order int) string {
	var b strings.Builder
	b.WriteString(frontmatter(c.CommandPath(), c.Short, order))
	b.WriteString(banner)
	writeCommand(&b, c, true)
	return b.String()
}

func writeCommand(b *strings.Builder, c *cobra.Command, top bool) {
	if !top {
		fmt.Fprintf(b, "## `%s`\n\n", c.CommandPath())
	}
	text := c.Long
	if text == "" {
		text = c.Short
	}
	if text != "" {
		b.WriteString(fence("text", text) + "\n")
	}
	b.WriteString("Usage:\n\n" + fence("sh", c.UseLine()) + "\n")
	if c.Example != "" {
		b.WriteString("Examples:\n\n" + fence("sh", c.Example) + "\n")
	}
	var subs []*cobra.Command
	for _, s := range c.Commands() {
		if documented(s) {
			subs = append(subs, s)
		}
	}
	if len(subs) > 0 {
		var rows [][]string
		for _, s := range subs {
			rows = append(rows, []string{code(s.CommandPath()), inline(s.Short)})
		}
		b.WriteString("Subcommands:\n\n" + table([]string{"Command", "What it does"}, rows) + "\n")
	}
	if fs := visible(c.LocalFlags()); len(fs) > 0 {
		b.WriteString("Flags:\n\n" + flagTable(c.LocalFlags()) + "\n")
	}
	if fs := visible(c.InheritedFlags()); len(fs) > 0 {
		b.WriteString("Inherited flags:\n\n" + flagTable(c.InheritedFlags()) + "\n")
	}
	for _, s := range subs {
		writeCommand(b, s, false)
	}
}

// visible returns the documented flags of fs: not hidden, not --help.
func visible(fs *pflag.FlagSet) []*pflag.Flag {
	var out []*pflag.Flag
	fs.VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && f.Name != "help" && f.Deprecated == "" {
			out = append(out, f)
		}
	})
	return out
}

func flagName(f *pflag.Flag) string {
	if f.Shorthand != "" {
		return code("-"+f.Shorthand) + ", " + code("--"+f.Name)
	}
	return code("--" + f.Name)
}

func flagDefault(f *pflag.Flag) string {
	switch f.DefValue {
	case "", "[]":
		return ""
	}
	return code(f.DefValue)
}

func flagTable(fs *pflag.FlagSet) string {
	var rows [][]string
	for _, f := range visible(fs) {
		rows = append(rows, []string{flagName(f), code(f.Value.Type()), flagDefault(f), inline(f.Usage)})
	}
	if len(rows) == 0 {
		return "None.\n"
	}
	return table([]string{"Flag", "Type", "Default", "Description"}, rows)
}
