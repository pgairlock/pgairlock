package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/script"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// sourceAdapters is the --from registry (migration sources spec): the shared
// registry REST and MCP use (migsource), copied so tests can add a tool.
var sourceAdapters = maps.Clone(migsource.Adapters)

// sourceTools lists the supported --from names, sorted.
func sourceTools() []string {
	out := make([]string, 0, len(sourceAdapters))
	for name := range sourceAdapters {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// sourceFlags are the flags that read migrations in a tool's layout
// (lint, plan, rehearse).
type sourceFlags struct {
	from, dir, pending, toolVersion, prismaParse string
	parse                                        source.PrismaParse

	lab         *labOptions // the lab --pending history reads from
	historyOnly bool        // the lab flags exist only for --pending history (lint, plan)
}

func (s *sourceFlags) register(c *cobra.Command) {
	c.Flags().StringVar(&s.from, "from", "", "read the migrations in this tool's layout from --dir instead of single files (supported: "+strings.Join(sourceTools(), ", ")+")")
	c.Flags().StringVar(&s.dir, "dir", "", "with --from: the tool's migrations directory")
	c.Flags().StringVar(&s.pending, "pending", "all", "with --from: the pending migrations: all, after:<id>, or history (those the tool's history table does not record as applied, read from a disposable clone of the lab template: needs the lab)")
	c.Flags().StringVar(&s.toolVersion, "tool-version", "", "with --from: the version of the tool that runs the migrations (for example 13.13.0; for drizzle, the drizzle-orm version)")
	c.Flags().StringVar(&s.prismaParse, "prisma-parse", "", "with --from prisma: declare how Prisma's parser treats a file outside pgairlock's support boundary: split or whole (a declared fact: the proof is at best amber)")
}

// selected validates the flags and returns the adapter, or nil when no
// migration source is selected. singles names the single-file inputs given
// (positional files, --file, --undo), which are exclusive with --from/--dir.
// Every error is a usage error.
func (s *sourceFlags) selected(c *cobra.Command, singles string) (source.Adapter, source.Pending, error) {
	if s.from == "" && s.dir == "" {
		for _, f := range []string{"pending", "tool-version", "prisma-parse"} {
			if c.Flags().Changed(f) {
				return nil, source.Pending{}, fmt.Errorf("--%s needs --from and --dir", f)
			}
		}
		return nil, source.Pending{}, s.checkHistoryLab(c, source.Pending{})
	}
	switch {
	case singles != "":
		return nil, source.Pending{}, fmt.Errorf("%s and --from/--dir are mutually exclusive: pass single files, or a tool's migrations directory", singles)
	case s.from == "":
		return nil, source.Pending{}, fmt.Errorf("--dir needs --from <tool> (supported: %s)", strings.Join(sourceTools(), ", "))
	case s.dir == "":
		return nil, source.Pending{}, fmt.Errorf("--from needs --dir <migrations directory>")
	}
	a, ok := sourceAdapters[s.from]
	if !ok {
		return nil, source.Pending{}, fmt.Errorf("unknown migration tool %q (supported: %s)", s.from, strings.Join(sourceTools(), ", "))
	}
	p, err := source.ParsePending(s.pending)
	if err != nil {
		return nil, source.Pending{}, fmt.Errorf("--pending: %v", err)
	}
	if s.prismaParse != "" && s.from != "prisma" {
		return nil, source.Pending{}, fmt.Errorf("--prisma-parse needs --from prisma")
	}
	if s.parse, err = source.ParsePrismaParse(s.prismaParse); err != nil {
		return nil, source.Pending{}, fmt.Errorf("--prisma-parse: %v", err)
	}
	if err := s.checkHistoryLab(c, p); err != nil {
		return nil, source.Pending{}, err
	}
	return a, p, nil
}

// load reads the pending migrations; with --pending history it first reads
// the tool's history table from the lab. It loads through migsource, the
// loader REST and MCP use too (M-AC10). A failure is an invalid-input
// envelope naming the file (as a path under --dir) and line.
func (s *sourceFlags) load(ctx context.Context, a source.Adapter, p source.Pending) (source.Result, *envelope.Envelope) {
	if p.History {
		var fail *envelope.Envelope
		if p, fail = s.history(ctx, a, p); fail != nil {
			return source.Result{}, fail
		}
	}
	res, err := migsource.LoadDirApplied(a, migsource.Spec{Tool: s.from, ToolVersion: s.toolVersion, Pending: s.pending, PrismaParse: s.prismaParse}, s.dir, p.Applied)
	if err != nil {
		return source.Result{}, s.fail(err)
	}
	return res, nil
}

func (s *sourceFlags) options(p source.Pending) source.Options {
	return source.Options{Dir: s.dir, ToolVersion: s.toolVersion, Pending: p, PrismaParse: s.parse}
}

// fail is the invalid-input envelope of an adapter error.
func (s *sourceFlags) fail(err error) *envelope.Envelope {
	msg := err.Error()
	if se, ok := source.AsSemantics(err); ok {
		at := *se
		at.Path = s.path(se.Path)
		msg = at.Error()
	}
	env := failEnv(envelope.CodeInvalidInput, msg, "Fix the migration or the tool configuration named in the error, then run the command again.",
		"pgairlock rehearses only what it can reproduce exactly as "+s.from+" runs it; nothing was executed and no proof was written.")
	return &env
}

// path is an origin path (relative to --dir) as the user names it: under --dir.
func (s *sourceFlags) path(rel string) string {
	if rel == "" {
		return filepath.ToSlash(filepath.Clean(s.dir))
	}
	return filepath.ToSlash(filepath.Join(s.dir, filepath.FromSlash(rel)))
}

// warn prints the source's warnings: lint and plan write no proof to carry them.
func (s *sourceFlags) warn(w io.Writer, res source.Result) {
	for _, m := range res.Source.Warnings {
		fmt.Fprintf(w, "warning: %s\n", m)
	}
}

// args says how to repeat the selection on another command.
func (s *sourceFlags) args() string {
	a := fmt.Sprintf("--from %s --dir %s", s.from, s.dir)
	if s.toolVersion != "" {
		a += " --tool-version " + s.toolVersion
	}
	if s.pending != "" && s.pending != "all" {
		a += " --pending " + s.pending
	}
	if s.prismaParse != "" { // the declaration is part of the input (review of #302)
		a += " --prisma-parse " + s.prismaParse
	}
	return a
}

// scriptPlan plans the script as the rehearsal does without a lab.
func scriptPlan(res source.Result) plan.Plan {
	res.Script.Tool = res.Source.Tool
	pl := plan.BuildScript(res.Script, plan.Options{})
	pl.File.Name = res.Source.Tool
	return pl
}

// lintFinding is a lint finding with the migration it was written in (only
// for a migration source; single files keep their output).
type lintFinding struct {
	lint.Finding
	Migration string `json:"migration,omitempty"`
}

// lintScript lints a migration source: statements the tool itself sends are
// excluded (the user cannot change them), findings name the file under --dir,
// the line in that file and the migration, in execution order.
func (s *sourceFlags) lintScript(res source.Result) (plan.Plan, []lintFinding) {
	pl := scriptPlan(res)
	stmts := res.Script.Statements()
	var out []lintFinding
	for _, f := range lintPlan(pl) {
		var origin script.Origin
		if f.Statement > 0 && f.Statement <= len(pl.Statements) {
			if pl.Statements[f.Statement-1].Tool {
				continue
			}
			origin = stmts[f.Statement-1].Origin
		} else if i := slices.IndexFunc(stmts, func(s script.Statement) bool { return s.Origin.Path == f.File }); i >= 0 {
			origin = stmts[i].Origin // a finding about a directive names only its file
		}
		if f.File != "" && f.File != pl.File.Name {
			f.File = s.path(f.File)
		}
		out = append(out, lintFinding{Finding: f, Migration: origin.Migration})
	}
	slices.SortStableFunc(out, func(a, b lintFinding) int { return cmp.Compare(a.Statement, b.Statement) })
	return pl, out
}

// printScriptPlan is the human plan of a migration source: segments, batches
// and each statement's origin, then the source facts and plan findings.
func (s *sourceFlags) printScriptPlan(w io.Writer, res source.Result, pl plan.Plan) {
	src := res.Source
	fmt.Fprintf(w, "%s %s (version from %s), %s, pending: %s\n", src.Tool, src.ToolVersion, src.VersionSource, s.path(""), strings.Join(src.Pending, ", "))
	stmts := res.Script.Statements()
	n := 0
	for i, seg := range res.Script.Segments {
		mode := "transaction"
		if !seg.Tx {
			mode = "no transaction"
		}
		if seg.Savepoints != script.SavepointsNone {
			mode += ", savepoints " + string(seg.Savepoints)
		}
		fmt.Fprintf(w, "segment %d (%s)\n", i+1, mode)
		for j, b := range seg.Batches {
			fmt.Fprintf(w, "  batch %d (%s)\n", j+1, b.Issuer)
			for range b.Statements {
				n++
				ps, o := pl.Statements[n-1], stmts[n-1].Origin
				op := string(ps.Operation)
				if ps.Unknown {
					op += " (unknown)"
				}
				at := "tool"
				if o.Path != "" {
					at = fmt.Sprintf("%s:%d (migration %s)", s.path(o.Path), o.Line, o.Migration)
				}
				fmt.Fprintf(w, "    %d  %s  %-28s %-24s requires %s\n", ps.N, at, op, ps.Lock, strings.Join(ps.Requires, ", "))
			}
		}
	}
	for _, f := range src.Facts {
		fmt.Fprintf(w, "  fact %s %s (migration %s, %s): %s\n", f.Kind, f.Name, f.Migration, s.path(f.Path), f.Detail)
	}
	for _, f := range pl.Findings {
		at := ""
		if f.Statement > 0 && f.Statement <= len(stmts) {
			at = fmt.Sprintf(" %s:%d", s.path(stmts[f.Statement-1].Origin.Path), stmts[f.Statement-1].Origin.Line)
		}
		fmt.Fprintf(w, "  ! statement %d%s %s: %s\n", f.Statement, at, f.Code, f.Message)
	}
}
