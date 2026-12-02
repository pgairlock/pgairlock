package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// docCommandFiles are the hand-written documents whose shell examples are
// checked against the command tree (issue #263). Generated reference pages
// are built from the tree and checked by cmd/docsgen instead.
func docCommandFiles(t *testing.T) []string {
	t.Helper()
	files := []string{"../../README.md"}
	pages, err := filepath.Glob("../../docs/site/src/content/docs/*.md*")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, pages...)
	if !slices.Contains(files, "../../docs/site/src/content/docs/quickstart.md") {
		t.Fatalf("quickstart not found in %q", files)
	}
	return files
}

// DocCommand is one `pgairlock …` command shown in a shell code block.
type docCommand struct {
	Line int
	Args []string // without the leading "pgairlock"
}

var envAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

var shellFence = regexp.MustCompile("^\\s*```(sh|bash|shell|console|zsh)?\\s*$")

// docCommands extracts every command that starts with `pgairlock ` from the
// shell code blocks of a Markdown document: continuation lines are joined,
// a leading "$ " prompt and trailing comments are dropped, and a line is
// split at &&, ||, ; and |.
func docCommands(text string) ([]docCommand, error) {
	var out []docCommand
	inShell, inFence := false, false
	var pending string
	pendingLine := 0
	for i, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			if inFence {
				inFence, inShell = false, false
			} else {
				inFence, inShell = true, shellFence.MatchString(line)
			}
			continue
		}
		if !inShell {
			continue
		}
		if pending == "" {
			pendingLine = i + 1
		}
		if strings.HasSuffix(trim, "\\") {
			pending += strings.TrimSuffix(trim, "\\") + " "
			continue
		}
		full := pending + trim
		pending = ""
		full = strings.TrimPrefix(full, "$ ")
		words, err := shellWords(full)
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", pendingLine, err)
		}
		var cur []string
		flush := func() {
			for len(cur) > 0 && envAssign.MatchString(cur[0]) {
				cur = cur[1:]
			}
			if len(cur) > 1 && cur[0] == "pgairlock" {
				out = append(out, docCommand{Line: pendingLine, Args: cur[1:]})
			}
			cur = nil
		}
		for _, w := range words {
			switch w {
			case "&&", "||", ";", "|":
				flush()
			default:
				cur = append(cur, w)
			}
		}
		flush()
	}
	return out, nil
}

// shellWords splits a command line into words with single and double quotes,
// stopping at an unquoted #. Operators (&&, ||, ;, |) are separate words.
func shellWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	end := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' || c == '"':
			j := strings.IndexByte(s[i+1:], c)
			if j < 0 {
				return nil, fmt.Errorf("unterminated quote in %q", s)
			}
			cur.WriteString(s[i+1 : i+1+j])
			inWord = true
			i += j + 1
		case c == ' ' || c == '\t':
			end()
		case c == '#' && !inWord:
			end()
			return words, nil
		case c == '&' || c == '|' || c == ';':
			end()
			op := string(c)
			if i+1 < len(s) && (s[i+1] == '&' || s[i+1] == '|') && c != ';' {
				op += string(s[i+1])
				i++
			}
			words = append(words, op)
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	end()
	return words, nil
}

// docCommandErrors checks a command against the command tree: the
// subcommand exists and every flag parses.
func docCommandErrors(args []string) error {
	root := Root(Deps{Getenv: func(string) string { return "" }, OSUser: "docs", Version: "docs"})
	cmd, rest, err := root.Find(args)
	if err != nil {
		return err
	}
	if cmd == root && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		return fmt.Errorf("unknown command %q", rest[0])
	}
	if cmd.HasSubCommands() && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		return fmt.Errorf("unknown command %q for %q", rest[0], cmd.CommandPath())
	}
	if err := cmd.ParseFlags(rest); err != nil {
		return fmt.Errorf("%s: %v", cmd.CommandPath(), err)
	}
	return nil
}

// offline commands run without a lab or a state database.
var offline = []string{"lint", "plan", "diff"}

// runnable rewrites file arguments to the repository root and reports whether
// the command can run in a unit test: it is offline and every argument that
// names a file exists in the repository.
func runnable(args []string) ([]string, bool) {
	if !slices.Contains(offline, args[0]) {
		return nil, false
	}
	out := slices.Clone(args)
	for i, a := range out {
		if strings.HasPrefix(a, "-") || !(strings.Contains(a, "/") || strings.HasSuffix(a, ".sql")) {
			continue
		}
		p := filepath.Join("..", "..", a)
		if _, err := os.Stat(p); err != nil {
			return nil, false
		}
		out[i] = p
	}
	return out, true
}

// Issue #263: every `pgairlock …` command in the shell blocks of README.md
// and the hand-written site pages exists with the flags it shows, every
// `pgairlock …` code span names real commands and flags, and the offline
// commands whose files are in the repository run without a usage or
// environment error. Commands that need the lab (lab init, rehearse, prove
// on a rehearsal's proof, doctor) are checked statically only: running the
// quickstart needs a multi-million-row template, which the integration job
// does not build.
func TestDocumentedCommandsExist(t *testing.T) {
	total, ran := 0, 0
	for _, f := range docCommandFiles(t) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		cmds, err := docCommands(string(b))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		name := strings.TrimPrefix(f, "../../")
		for _, c := range cmds {
			total++
			if err := docCommandErrors(c.Args); err != nil {
				t.Errorf("%s:%d: pgairlock %s: %v", name, c.Line, strings.Join(c.Args, " "), err)
				continue
			}
			args, ok := runnable(c.Args)
			if !ok {
				continue
			}
			ran++
			var out, errb bytes.Buffer
			code := Run(context.Background(), args, Deps{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }})
			if code != 0 && code != 1 {
				t.Errorf("%s:%d: pgairlock %s exited %d: %s", name, c.Line, strings.Join(c.Args, " "), code, errb.String())
			}
		}
		for _, e := range docReferenceErrors(string(b)) {
			t.Errorf("%s: %s", name, e)
		}
	}
	if total < 8 || ran == 0 {
		t.Fatalf("found %d documented commands and ran %d; did the docs' format change?", total, ran)
	}
	t.Logf("%d documented commands checked, %d run offline", total, ran)
}

// docReferenceErrors is skillReferenceErrors for user docs: code spans name
// real commands, flags, rules and attacks, and a flag named on its own
// (`--undo`) must be a flag of some command (docs mention flags of commands
// shown in shell blocks, not only in code spans).
func docReferenceErrors(text string) []string {
	var errs []string
	for _, e := range skillReferenceErrors(text) {
		if !strings.HasSuffix(e, "is not a flag of any command the text uses") {
			errs = append(errs, e)
		}
	}
	flags := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.Flags().VisitAll(func(f *pflag.Flag) { flags["--"+f.Name] = true })
		c.InheritedFlags().VisitAll(func(f *pflag.Flag) { flags["--"+f.Name] = true })
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(Root(Deps{Getenv: func(string) string { return "" }, OSUser: "docs", Version: "docs"}))
	for _, m := range skillLoneFlg.FindAllStringSubmatch(text, -1) {
		if !flags[m[1]] {
			errs = append(errs, "flag "+m[1]+" is not a flag of any pgairlock command")
		}
	}
	return errs
}

// The check rejects commands and flags that do not exist (RED for the check).
func TestDocCommandCheckRejectsUnknown(t *testing.T) {
	text := "```sh\n$ pgairlock lint --no-such-flag x.sql\npgairlock frobnicate\nFOO=1 pgairlock lab init && pgairlock admin team nope\n" +
		"pgairlock rehearse \\\n  --file V1.sql --undoo U1.sql # comment --bogus\n```\n\n```yaml\nrun: pgairlock nothing --here\n```\n"
	cmds, err := docCommands(text)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cmds {
		e := docCommandErrors(c.Args)
		got = append(got, fmt.Sprintf("%d %s: %v", c.Line, strings.Join(c.Args, " "), e))
	}
	want := []string{
		"2 lint --no-such-flag x.sql: pgairlock lint: unknown flag: --no-such-flag",
		`3 frobnicate: unknown command "frobnicate" for "pgairlock"`,
		"4 lab init: <nil>",
		"4 admin team nope: " + `unknown command "nope" for "pgairlock admin team"`,
		"5 rehearse --file V1.sql --undoo U1.sql: pgairlock rehearse: unknown flag: --undoo",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if errs := docReferenceErrors("`--undo` and `--json` exist; `--nope` does not; `pgairlock lint --nah`"); !slices.Equal(errs, []string{
		"`pgairlock lint` has no flag --nah", "flag --nope is not a flag of any pgairlock command"}) {
		t.Errorf("docReferenceErrors = %q", errs)
	}
	ok, err := docCommands("```sh\npgairlock lint --json docs/demo/V7__customer_idx.sql | jq .\n```\n")
	if err != nil || len(ok) != 1 || docCommandErrors(ok[0].Args) != nil {
		t.Errorf("valid command rejected: %v %v", ok, err)
	}
}
