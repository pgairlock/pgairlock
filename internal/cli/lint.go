package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

type lintData struct {
	Files    int           `json:"files"`
	Findings []lintFinding `json:"findings"`
}

func lintCommand(d *Deps) *cobra.Command {
	var format string
	var asJSON bool
	var src sourceFlags
	var lo labOptions
	c := &cobra.Command{
		Use:   "lint (FILE... | --from TOOL --dir DIR [--pending all|after:<id>|history] [--tool-version V])",
		Short: "Lint migration files for locking hazards (exit 1 on error findings)",
		Args: func(cmd *cobra.Command, args []string) error {
			if src.from != "" || src.dir != "" {
				return nil // checked with the other source flags in RunE
			}
			return cobra.MinimumNArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, files []string) error {
			start := d.Now()
			lo.resolve(d)
			if format != "text" && format != "json" && format != "sarif" {
				return emit(d, asJSON, start, failEnv(envelope.CodeUsage, "--format must be text, json or sarif", "Use --format text|json|sarif."), 0, nil)
			}
			if asJSON {
				format = "json"
			}
			singles := ""
			if len(files) > 0 {
				singles = "FILE arguments"
			}
			adapter, pending, err := src.selected(cmd, singles)
			if err != nil {
				return emit(d, format == "json", start, failEnv(envelope.CodeUsage, err.Error(), "See pgairlock lint --help."), 0, nil)
			}
			data := lintData{Findings: []lintFinding{}}
			var all []lint.Finding
			var located []render.Finding
			if adapter != nil {
				res, fail := src.load(cmd.Context(), adapter, pending)
				if fail != nil {
					return emit(d, format == "json", start, *fail, 0, nil)
				}
				src.warn(d.Stderr, res)
				p, fs := src.lintScript(res)
				data.Files = len(res.Source.Pending)
				data.Findings = append(data.Findings, fs...)
				for _, f := range fs {
					all = append(all, f.Finding)
				}
				located = sarifFindings(p, all)
			}
			for _, f := range files {
				p, _, err := loadFile(f)
				if err != nil {
					return emit(d, format == "json", start, failEnv(envelope.CodeInvalidInput, fmt.Sprintf("cannot read %s: %v", f, err), "Pass existing migration files."), 0, nil)
				}
				fs := lintPlan(p)
				data.Files++
				for _, x := range fs {
					data.Findings = append(data.Findings, lintFinding{Finding: x})
				}
				all = append(all, fs...)
				located = append(located, sarifFindings(p, fs)...)
			}
			code := envelope.ExitOK
			if hasErrors(all) {
				code = envelope.ExitFindings
			}
			if format == "sarif" {
				b, err := render.SARIF(render.SARIFInput{ToolVersion: d.Version, Rules: sarifRules(), Findings: located})
				if err != nil {
					return err
				}
				if _, err := d.Stdout.Write(b); err != nil {
					return err
				}
				if code != envelope.ExitOK {
					return exitCode(code)
				}
				return nil
			}
			active := len(lint.Active(all))
			ignored := len(all) - active
			env := envelope.OK(data)
			switch {
			case active > 0 && adapter != nil:
				env.NextAction = "Fix the findings in the migrations named by file and line."
			case active > 0:
				env.NextAction = `Fix the findings, or suppress one with -- pgairlock:ignore PGAnnn reason="…" on the line above the statement.`
			case adapter != nil:
				env.NextAction = "pgairlock rehearse " + src.args() + " to measure the pending migrations on a lab clone."
			default:
				env.NextAction = "pgairlock rehearse --file <V file> to measure the change on a lab clone."
			}
			return emit(d, format == "json", start, env, code, func(w io.Writer) {
				for _, f := range data.Findings {
					if f.Ignored() {
						fmt.Fprintf(w, "%s:%d: %s %s ignored (%s): %s\n", f.File, f.Line, f.Rule, f.Severity, f.Reason, f.Message)
						continue
					}
					fmt.Fprintf(w, "%s:%d: %s %s: %s\n", f.File, f.Line, f.Rule, f.Severity, f.Message)
					if f.Fix != "" {
						fmt.Fprintf(w, "  fix: %s\n", f.Fix)
					}
				}
				fmt.Fprintf(w, "%d file(s), %d finding(s)", data.Files, active)
				if ignored > 0 {
					fmt.Fprintf(w, ", %d ignored", ignored)
				}
				fmt.Fprintln(w)
			})
		},
	}
	c.Flags().StringVar(&format, "format", "text", "output format: text, json (envelope) or sarif")
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope (same as --format json)")
	src.register(c)
	src.registerHistoryLab(c, &lo)
	return c
}
