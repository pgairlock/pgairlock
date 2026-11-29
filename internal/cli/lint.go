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
	Files    int            `json:"files"`
	Findings []lint.Finding `json:"findings"`
}

func lintCommand(d *Deps) *cobra.Command {
	var format string
	var asJSON bool
	c := &cobra.Command{
		Use:   "lint FILE...",
		Short: "Lint migration files for locking hazards (exit 1 on error findings)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, files []string) error {
			start := d.Now()
			if format != "text" && format != "json" && format != "sarif" {
				return emit(d, asJSON, start, failEnv(envelope.CodeUsage, "--format must be text, json or sarif", "Use --format text|json|sarif."), 0, nil)
			}
			if asJSON {
				format = "json"
			}
			data := lintData{Findings: []lint.Finding{}}
			var located []render.Finding
			for _, f := range files {
				p, _, err := loadFile(f)
				if err != nil {
					return emit(d, format == "json", start, failEnv(envelope.CodeInvalidInput, fmt.Sprintf("cannot read %s: %v", f, err), "Pass existing migration files."), 0, nil)
				}
				fs := lintPlan(p)
				data.Files++
				data.Findings = append(data.Findings, fs...)
				located = append(located, sarifFindings(p, fs)...)
			}
			code := envelope.ExitOK
			if hasErrors(data.Findings) {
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
			active := len(lint.Active(data.Findings))
			ignored := len(data.Findings) - active
			env := envelope.OK(data)
			if active > 0 {
				env.NextAction = `Fix the findings, or suppress one with -- pgairlock:ignore PGAnnn reason="…" on the line above the statement.`
			} else {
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
	return c
}
