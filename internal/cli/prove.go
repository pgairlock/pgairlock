package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/lint"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
	"github.com/pgairlock/pgairlock/schema"
)

// Output file names of `prove --out DIR` (the GitHub Action contract, action/README.md).
const (
	outProof    = "proof.json"
	outMarkdown = "proof.md"
	outSARIF    = "pgairlock.sarif"
)

type proveData struct {
	Verdict      proof.Verdict `json:"verdict"`
	ProofDigest  string        `json:"proof_digest"`
	Out          string        `json:"out,omitempty"`
	Files        []string      `json:"files,omitempty"`
	LintFindings int           `json:"lint_findings"`
	Reasons      []string      `json:"reasons"`
	Format       string        `json:"format,omitempty"`
	Content      string        `json:"content,omitempty"`
}

func proveCommand(d *Deps) *cobra.Command {
	var lo labOptions
	var proofPath, format, out string
	var asJSON bool
	c := &cobra.Command{
		Use:   "prove (--proof proof.json --format md|sarif|json | --out DIR -- FILE...)",
		Short: "Render a proof, or lint + rehearse migration files and write proof.json, proof.md and pgairlock.sarif",
		Long: `Two modes:
  pgairlock prove --proof proof.json --format md|sarif|json
      render an existing proof (the verdict is re-checked by code).
  pgairlock prove --json --out DIR [--pg-version N] -- FILE...
      lint every file, rehearse the single forward file (U… files are undo files),
      and write DIR/proof.json, DIR/proof.md and DIR/pgairlock.sarif (GitHub Action contract).
Exit codes: 0 green, 1 red or lint errors, 2 usage, 3 amber, 4 policy refusal, 5 environment.`,
		RunE: func(cmd *cobra.Command, files []string) error {
			start := d.Now()
			switch {
			case proofPath != "" && out == "" && len(files) == 0:
				return renderProof(d, start, proofPath, format, asJSON)
			case out != "" && proofPath == "":
				lo.resolve(d)
				if err := validateChangeID(lo.changeID); err != nil {
					return emit(d, asJSON, start, failEnv(envelope.CodeUsage, err.Error(), "Pass the change request id as --cr CR-<n>, e.g. --cr CR-1."), 0, nil)
				}
				return proveFiles(cmd, d, start, &lo, out, files, asJSON)
			default:
				return emit(d, asJSON, start, failEnv(envelope.CodeUsage, "use either --proof FILE --format md|sarif|json, or --out DIR -- FILE...",
					"See pgairlock prove --help."), 0, nil)
			}
		},
	}
	lo.register(c)
	c.Flags().StringVar(&proofPath, "proof", "", "proof JSON to render")
	c.Flags().StringVar(&format, "format", "md", "render format: md, sarif or json")
	c.Flags().StringVar(&out, "out", "", "directory for proof.json, proof.md and pgairlock.sarif")
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope")
	return c
}

func readProof(path string) (proof.Proof, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return proof.Proof{}, err
	}
	if err := schema.Validate(schema.ProofSchemaFor(b), b); err != nil {
		return proof.Proof{}, fmt.Errorf("%s is not a valid proof: %v", path, err)
	}
	var p proof.Proof
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return proof.Proof{}, err
	}
	if got := proof.ComputeVerdict(p); got != p.Verdict {
		return proof.Proof{}, fmt.Errorf("%s states verdict %s but the observations give %s", path, p.Verdict, got)
	}
	return p, nil
}

func renderProof(d *Deps, start time.Time, path, format string, asJSON bool) error {
	p, err := readProof(path)
	if err != nil {
		return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, err.Error(), "Pass a proof written by pgairlock rehearse or prove."), 0, nil)
	}
	var content []byte
	switch format {
	case "md":
		content = []byte(render.Markdown(p))
	case "sarif":
		if content, err = render.SARIF(render.SARIFInput{ToolVersion: d.Version, Verdict: p.Verdict, Findings: render.ProofFindings(p, nil)}); err != nil {
			return err
		}
	case "json":
		if content, err = json.MarshalIndent(p, "", "  "); err != nil {
			return err
		}
		content = append(content, '\n')
	default:
		return emit(d, asJSON, start, failEnv(envelope.CodeUsage, "--format must be md, sarif or json", "Use --format md|sarif|json."), 0, nil)
	}
	_, reasons := proof.Evaluate(p)
	data := proveData{Verdict: p.Verdict, ProofDigest: p.ProofDigest, Reasons: orEmpty(reasons), Format: format, Content: string(content)}
	env := envelope.OK(data)
	env.Hints = []string{proof.Label}
	return emit(d, asJSON, start, env, exitForVerdict(p), func(w io.Writer) { _, _ = w.Write(content) })
}

// splitFiles separates forward files from undo files (base name starting with U).
func splitFiles(files []string) (forward []string, undo map[string]string) {
	undo = map[string]string{}
	for _, f := range files {
		base := filepath.Base(f)
		if strings.HasPrefix(base, "U") {
			undo[base[1:]] = f
			continue
		}
		forward = append(forward, f)
	}
	return forward, undo
}

func proveFiles(cmd *cobra.Command, d *Deps, start time.Time, lo *labOptions, out string, files []string, asJSON bool) error {
	usage := func(msg string) error {
		return emit(d, asJSON, start, failEnv(envelope.CodeUsage, msg, "Pass the changed migration: pgairlock prove --out DIR -- V2__x.sql [U2__x.sql]."), 0, nil)
	}
	if len(files) == 0 {
		return usage("no migration files given")
	}
	for _, f := range files {
		if strings.HasPrefix(f, "-") {
			return usage(fmt.Sprintf("file name %q starts with '-'", f))
		}
	}
	forward, undo := splitFiles(files)
	if len(forward) != 1 {
		return usage(fmt.Sprintf("v0.1 rehearses one forward migration per run, got %d; pass only the changed migration", len(forward)))
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return emit(d, asJSON, start, failEnv(envelope.CodeEnvironment, err.Error(), "Check the --out directory."), 0, nil)
	}

	// Lint every file.
	var findings []lint.Finding
	var located []render.Finding
	plans := map[string]plan.Plan{}
	for _, f := range files {
		p, _, err := loadFile(f)
		if err != nil {
			return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, fmt.Sprintf("cannot read %s: %v", f, err), "Pass existing migration files."), 0, nil)
		}
		plans[f] = p
		fs := lintPlan(p)
		findings = append(findings, fs...)
		located = append(located, sarifFindings(p, fs)...)
	}

	// Rehearse the forward file.
	fwdPath := forward[0]
	fwd, _ := readRehearseFile(fwdPath)
	var u *rehearse.File
	if up, ok := undo[filepath.Base(fwdPath)[1:]]; ok {
		f, err := readRehearseFile(up)
		if err != nil {
			return usage(err.Error())
		}
		u = &f
	}
	res, err := runRehearsal(cmd.Context(), lo, fwd, u)
	if err != nil {
		return emit(d, asJSON, start, labFail(err), 0, nil)
	}
	p := res.Proof
	verdict, reasons := proof.Evaluate(p)

	// SARIF: lint findings plus broken invariants pinned to the statement lines, with repo paths.
	lines := map[render.StatementRef]int{}
	for _, s := range plans[fwdPath].Statements {
		lines[render.StatementRef{File: fwd.Name, N: s.N}] = s.Line
	}
	for _, f := range render.ProofFindings(p, lines) {
		if f.File == fwd.Name {
			f.File = filepath.ToSlash(fwdPath)
		}
		located = append(located, f)
	}
	sarif, err := render.SARIF(render.SARIFInput{ToolVersion: d.Version, Verdict: verdict, Rules: sarifRules(), Findings: located})
	if err != nil {
		return err
	}
	md := render.Markdown(p) + lintMarkdown(findings)

	if err := writeJSONFile(filepath.Join(out, outProof), p); err == nil {
		err = os.WriteFile(filepath.Join(out, outMarkdown), []byte(md), 0o644)
		if err == nil {
			err = os.WriteFile(filepath.Join(out, outSARIF), sarif, 0o644)
		}
		if err != nil {
			return emit(d, asJSON, start, failEnv(envelope.CodeEnvironment, err.Error(), "Check the --out directory."), 0, nil)
		}
	} else {
		return emit(d, asJSON, start, failEnv(envelope.CodeEnvironment, err.Error(), "Check the --out directory."), 0, nil)
	}

	code := envelope.ExitCodeForVerdict(verdict)
	if hasErrors(findings) && code != envelope.ExitFindings {
		code = envelope.ExitFindings
	}
	data := proveData{Verdict: verdict, ProofDigest: p.ProofDigest, Out: out, Files: files, LintFindings: len(lint.Active(findings)), Reasons: orEmpty(reasons)}
	env := envelope.OK(data)
	env.Hints = []string{proof.Label}
	if code == envelope.ExitOK {
		env.NextAction = "A DBA reviews the green proof (" + filepath.Join(out, outMarkdown) + ")."
	} else {
		env.NextAction = "Change the migration to address the reasons and lint findings, then run prove again."
		env.Recovery = reasons
	}
	return emit(d, asJSON, start, env, code, func(w io.Writer) {
		fmt.Fprintf(w, "verdict %s, %d lint finding(s); wrote %s, %s and %s in %s\n", verdict, len(lint.Active(findings)), outProof, outMarkdown, outSARIF, out)
	})
}

// lintMarkdown appends lint findings to the PR comment; untrusted text is escaped.
func lintMarkdown(fs []lint.Finding) string {
	var b strings.Builder
	b.WriteString("\n**Lint findings**\n")
	if len(fs) == 0 {
		b.WriteString("- None.\n")
		return b.String()
	}
	for _, f := range fs {
		if f.Ignored() {
			fmt.Fprintf(&b, "- %s %s at %s line %d ignored (%s): %s\n", f.Rule, f.Severity, render.Text(f.File), f.Line, render.Text(f.Reason), render.Text(f.Message))
			continue
		}
		fmt.Fprintf(&b, "- %s %s at %s line %d: %s\n", f.Rule, f.Severity, render.Text(f.File), f.Line, render.Text(f.Message))
	}
	return b.String()
}
