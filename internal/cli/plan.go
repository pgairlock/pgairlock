package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

type planStatement struct {
	N         int      `json:"n"`
	Line      int      `json:"line"`
	Operation string   `json:"operation"`
	Lock      string   `json:"lock"`
	Subjects  []string `json:"subjects"`
	Requires  []string `json:"requires"`
	Unknown   bool     `json:"unknown"`
	SQL       string   `json:"sql"`
}

type planFinding struct {
	Code    string `json:"code"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

type planData struct {
	File          string          `json:"file"`
	Transactional bool            `json:"transactional"`
	Statements    []planStatement `json:"statements"`
	Findings      []planFinding   `json:"findings"`
}

func planCommand(d *Deps) *cobra.Command {
	var asJSON bool
	var src sourceFlags
	var lo labOptions
	c := &cobra.Command{
		Use:   "plan (FILE | --from TOOL --dir DIR [--pending all|after:<id>|history] [--tool-version V])",
		Short: "Show each statement's operation, lock and required invariants and attacks",
		Long: `Show each statement's operation, lock and required invariants and attacks.
With --from, show the execution script the tool would run: its segments (one
transaction, or none), batches and each statement's file, line and migration.
--json describes a single file (schema plan.v1) and is not available with --from yet.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if src.from != "" || src.dir != "" {
				return nil // checked with the other source flags in RunE
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			start := d.Now()
			lo.resolve(d)
			singles := ""
			if len(args) > 0 {
				singles = "a FILE argument"
			}
			adapter, pending, err := src.selected(cmd, singles)
			if err != nil {
				return emit(d, asJSON, start, failEnv(envelope.CodeUsage, err.Error(), "See pgairlock plan --help."), 0, nil)
			}
			if adapter != nil {
				return planSource(cmd.Context(), d, start, &src, adapter, pending, asJSON)
			}
			p, _, err := loadFile(args[0])
			if err != nil {
				return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, fmt.Sprintf("cannot read %s: %v", args[0], err), "Pass an existing migration file."), 0, nil)
			}
			data := planData{File: args[0], Transactional: p.File.Transactional, Statements: []planStatement{}, Findings: []planFinding{}}
			unknown := false
			for _, s := range p.Statements {
				ps := planStatement{N: s.N, Line: s.Line, Operation: string(s.Operation), Lock: string(s.Lock),
					Subjects: orEmpty(s.Subjects), Requires: orEmpty(s.Requires), Unknown: s.Unknown, SQL: s.SQL}
				unknown = unknown || s.Unknown
				data.Statements = append(data.Statements, ps)
			}
			for _, f := range p.Findings {
				data.Findings = append(data.Findings, planFinding{Code: f.Code, Line: f.Line, Message: f.Message})
			}
			env := envelope.OK(data)
			env.NextAction = "pgairlock rehearse --file " + args[0] + " to measure these locks on a lab clone."
			if unknown {
				env.Hints = append(env.Hints, "Some statements are not modelled without a lab (an unqualified name is resolved only when rehearse confirms search_path {public}); what rehearse cannot resolve keeps the proof from being green.")
			}
			return emit(d, asJSON, start, env, envelope.ExitOK, func(w io.Writer) {
				mode := "transactional"
				if !data.Transactional {
					mode = "no-transaction"
				}
				fmt.Fprintf(w, "%s (%s)\n", data.File, mode)
				for _, s := range data.Statements {
					op := s.Operation
					if s.Unknown {
						op += " (unknown)"
					}
					fmt.Fprintf(w, "  %d  line %d  %-28s %-24s requires %s\n", s.N, s.Line, op, s.Lock, strings.Join(s.Requires, ", "))
				}
				for _, f := range data.Findings {
					fmt.Fprintf(w, "  ! line %d %s: %s\n", f.Line, f.Code, f.Message)
				}
			})
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope")
	src.register(c)
	src.registerHistoryLab(c, &lo)
	return c
}

// planSource plans a migration source. The plan.v1 JSON shape describes one
// file and has no place for segments, batches or origins, so --json is
// refused instead of returning a lossy single-file shape.
func planSource(ctx context.Context, d *Deps, start time.Time, src *sourceFlags, adapter source.Adapter, pending source.Pending, asJSON bool) error {
	res, fail := src.load(ctx, adapter, pending)
	if fail != nil {
		return emit(d, asJSON, start, *fail, 0, nil)
	}
	if asJSON {
		return emit(d, true, start, failEnv(envelope.CodeUsage,
			"plan --json describes a single file (schema plan.v1), which has no shape for a migration source's segments, batches and origins",
			"Run pgairlock plan "+src.args()+" without --json, or pgairlock lint --json "+src.args()+"."), 0, nil)
	}
	src.warn(d.Stderr, res)
	pl := scriptPlan(res)
	env := envelope.OK(nil)
	return emit(d, false, start, env, envelope.ExitOK, func(w io.Writer) { src.printScriptPlan(w, res, pl) })
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
