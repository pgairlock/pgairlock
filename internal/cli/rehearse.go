package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/engine/rehearse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

type rehearseData struct {
	Verdict     proof.Verdict `json:"verdict"`
	ProofDigest string        `json:"proof_digest"`
	ManifestSHA string        `json:"manifest_sha"`
	Out         string        `json:"out,omitempty"`
	Reasons     []string      `json:"reasons"`
	Proof       *proof.Proof  `json:"proof,omitempty"`
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func rehearseCommand(d *Deps) *cobra.Command {
	var lo labOptions
	var file, undo, out string
	var asJSON bool
	c := &cobra.Command{
		Use:   "rehearse --file V.sql [--undo U.sql] [--workload workload.yaml] [--out proof.json]",
		Short: "Rehearse a migration on clones of the lab template and write the Change Proof",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			start := d.Now()
			lo.resolve(d)
			if err := validateChangeID(lo.changeID); err != nil {
				return emit(d, asJSON, start, failEnv(envelope.CodeUsage, err.Error(), "Pass the change request id as --cr CR-<n>, e.g. --cr CR-1."), 0, nil)
			}
			if file == "" {
				return emit(d, asJSON, start, failEnv(envelope.CodeUsage, "--file is required", "Pass the forward migration with --file V….sql."), 0, nil)
			}
			fwd, err := readRehearseFile(file)
			if err != nil {
				return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, err.Error(), "Pass an existing migration file."), 0, nil)
			}
			var u *rehearse.File
			if undo != "" {
				f, err := readRehearseFile(undo)
				if err != nil {
					return emit(d, asJSON, start, failEnv(envelope.CodeInvalidInput, err.Error(), "Pass an existing undo file."), 0, nil)
				}
				u = &f
			}
			res, err := runRehearsal(cmd.Context(), &lo, fwd, u)
			if err != nil {
				return emit(d, asJSON, start, labFail(err), 0, nil)
			}
			p := res.Proof
			v, reasons := proof.Evaluate(p)
			data := rehearseData{Verdict: v, ProofDigest: p.ProofDigest, ManifestSHA: p.ManifestSHA, Out: out, Reasons: orEmpty(reasons)}
			if out != "" {
				if err := writeJSONFile(out, p); err != nil {
					return emit(d, asJSON, start, failEnv(envelope.CodeEnvironment, fmt.Sprintf("cannot write %s: %v", out, err), "Check the --out path."), 0, nil)
				}
			} else {
				data.Proof = &p
			}
			env := envelope.OK(data)
			env.Hints = []string{proof.Label}
			if v == proof.VerdictGreen {
				env.NextAction = "A DBA reviews the green proof; render it with pgairlock prove --proof <file> --format md."
			} else {
				env.NextAction = "Change the migration to address the reasons and rehearse again."
				env.Recovery = reasons
			}
			return emit(d, asJSON, start, env, envelope.ExitCodeForVerdict(v), func(w io.Writer) {
				if out == "" {
					b, _ := json.MarshalIndent(p, "", "  ")
					fmt.Fprintln(w, string(b))
				} else {
					fmt.Fprintf(w, "proof written to %s\n", out)
				}
				fmt.Fprintf(d.Stderr, "verdict %s (%s)\n", v, proof.Label)
				for _, r := range reasons {
					fmt.Fprintln(d.Stderr, "  -", r)
				}
			})
		},
	}
	lo.register(c)
	c.Flags().StringVar(&file, "file", "", "forward migration file (V…sql)")
	c.Flags().StringVar(&undo, "undo", "", "undo migration file (U…sql), enables ATK-004")
	c.Flags().StringVar(&out, "out", "", "write the proof JSON to this file (default: stdout)")
	c.Flags().StringVar(&lo.workload, "workload", "", "declared synthetic workload (e.g. lab/workload.yaml): recorded in the manifest and the proof and replayed during the performance trial (default: none, probes only)")
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope")
	return c
}
