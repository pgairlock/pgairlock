package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

type getProofIn struct {
	ChangeID string `json:"change_id" jsonschema:"change request id, e.g. CR-12"`
	Format   string `json:"format,omitempty" jsonschema:"json (default) or markdown"`
}

type proofOut struct {
	Verdict  proof.Verdict `json:"verdict"`
	Proof    *proof.Proof  `json:"proof,omitempty"`
	Markdown string        `json:"markdown,omitempty"`
}

func init() { registry = append(registry, registerGetProof) }

func registerGetProof(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "get_proof",
		Description: "Read the latest Change Proof of a change request: verdict, observations, invariants, attacks, warnings and what was not checked. Read-only.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in getProofIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			if !changeIDPattern.MatchString(in.ChangeID) {
				return invalid("change_id must look like CR-12.", "Use the id returned by propose_change or list_changes.")
			}
			if in.Format != "" && in.Format != "json" && in.Format != "markdown" {
				return invalid("format must be json or markdown.", "Omit format or set it to json or markdown.")
			}
			pr, err := t.backend.GetProof(ctx, p, in.ChangeID)
			if err != nil {
				return fail(err)
			}
			out := proofOut{Verdict: pr.Verdict}
			if in.Format == "markdown" {
				out.Markdown = render.Markdown(pr)
			} else {
				out.Proof = &pr
			}
			env := envelope.OK(out)
			env.Hints = []string{proof.Label}
			if pr.Verdict == proof.VerdictGreen {
				env.NextAction = "Done for the agent: a DBA reviews this green proof in the console. Agents cannot approve."
				return env
			}
			env.NextAction = fmt.Sprintf("Change the migration to address the recovery items, then propose_change and rehearse_change again (verdict: %s).", pr.Verdict)
			for _, c := range render.Concerns(pr) {
				env.Recovery = append(env.Recovery, c.Text)
			}
			for _, a := range pr.Attacks {
				if a.Status != proof.AttackHeld {
					env.Recovery = append(env.Recovery, fmt.Sprintf("%s %s: %s", a.ID, a.Status, a.Report))
				}
			}
			return env
		})
	})
}
