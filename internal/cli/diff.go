package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/diff"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// derivedFile names the derived migration in plan and lint results; statement n is on line n.
const derivedFile = "derived.sql"

type diffPlan struct {
	Operation string   `json:"operation"`
	Lock      string   `json:"lock"`
	Subjects  []string `json:"subjects"`
	Requires  []string `json:"requires"`
	Unknown   bool     `json:"unknown"`
}

type diffStatement struct {
	diff.Statement
	Plan diffPlan `json:"plan"`
}

type diffData struct {
	Old        string          `json:"old"`
	New        string          `json:"new"`
	Statements []diffStatement `json:"statements"`
	Findings   []lint.Finding  `json:"findings"`
	Unknown    []diff.Unknown  `json:"unknown"`
}

// planDiff runs the derived statements through plan (knowing the old
// schema's indexes and constraints) and every lint rule.
func planDiff(old parse.Schema, r diff.Result) ([]diffStatement, []lint.Finding) {
	var text strings.Builder
	for _, s := range r.Statements {
		text.WriteString(s.SQL + ";\n")
	}
	p := plan.BuildWith(parse.ParseFile(derivedFile, text.String()), diff.PlanOptions(old))
	out := make([]diffStatement, len(r.Statements))
	for i, s := range r.Statements {
		out[i] = diffStatement{Statement: s, Plan: diffPlan{Operation: string(plan.Unknown), Subjects: []string{}, Requires: []string{}, Unknown: true}}
		if i < len(p.Statements) && len(p.Statements) == len(r.Statements) {
			ps := p.Statements[i]
			out[i].Plan = diffPlan{Operation: string(ps.Operation), Lock: string(ps.Lock), Subjects: orEmpty(ps.Subjects), Requires: orEmpty(ps.Requires), Unknown: ps.Unknown}
		}
	}
	return out, lintPlan(p)
}

func diffCommand(d *Deps) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "diff OLD.sql NEW.sql",
		Short: "Derive the DDL that turns one schema dump (pg_dump --schema-only) into another, with its plan and lint findings",
		Long: "Derive the DDL that turns OLD.sql into NEW.sql: add and drop table, column, index and constraint, and column type changes.\n" +
			"Every other difference is reported as unknown, never ignored. The derived statements go through plan and lint\n" +
			"(exit 1 on error findings).",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			start := d.Now()
			var schemas [2]parse.Schema
			for i, path := range args {
				b, err := os.ReadFile(path)
				if err != nil {
					return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, fmt.Sprintf("cannot read %s: %v", path, err),
						"Pass two existing schema dumps, for example from pg_dump --schema-only."), 0, nil)
				}
				schemas[i] = parse.ParseSchema(path, string(b))
			}
			r := diff.Schemas(schemas[0], schemas[1])
			data := diffData{Old: args[0], New: args[1], Unknown: r.Unknown}
			data.Statements, data.Findings = planDiff(schemas[0], r)
			code := envelope.ExitOK
			if hasErrors(data.Findings) {
				code = envelope.ExitFindings
			}
			env := envelope.OK(data)
			env.NextAction = "Save the statements as a migration file, fix the findings, then run pgairlock rehearse --file <file> to measure the locks on a lab clone."
			if n := len(data.Unknown); n > 0 {
				env.Hints = append(env.Hints, fmt.Sprintf("%d difference(s) are not derived (see unknown); write them by hand or confirm they do not matter.", n))
			}
			return emit(d, asJSON, start, env, code, func(w io.Writer) {
				for i, s := range data.Statements {
					op := s.Plan.Operation
					if s.Plan.Unknown {
						op += " (unknown)"
					}
					fmt.Fprintf(w, "%s;\n--   %s  %s  requires %s\n", s.SQL, op, s.Plan.Lock, strings.Join(s.Plan.Requires, ", "))
					for _, f := range data.Findings {
						if f.Statement == i+1 {
							fmt.Fprintf(w, "-- %s %s: %s\n", f.Rule, f.Severity, f.Message)
						}
					}
				}
				for _, u := range data.Unknown {
					side, what := "new", u.Reason // line numbers are in the new dump unless only in the old one
					if u.Side == "old" {
						side = "old"
					}
					if u.Object != "" {
						what = u.Object + ": " + what
					}
					fmt.Fprintf(w, "-- unknown (%s line %d): %s: %s\n", side, u.Line, what, strings.Join(strings.Fields(u.SQL), " "))
				}
				if n := len(data.Unknown); n > 0 {
					fmt.Fprintf(d.Stderr, "pgairlock diff: %d difference(s) not derived; see the -- unknown lines.\n", n)
				}
			})
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope")
	return c
}
