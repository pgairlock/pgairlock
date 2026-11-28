package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type changeIDIn struct {
	ChangeID string `json:"change_id" jsonschema:"change request id, e.g. CR-12"`
}

func init() { registry = append(registry, registerRehearseChange) }

func registerRehearseChange(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "rehearse_change",
		Description: "Rehearse a change request on a fresh clone of the lab template under a synthetic workload, run the required attacks and produce a Change Proof. Never touches production.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in changeIDIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			if !changeIDPattern.MatchString(in.ChangeID) {
				return invalid("change_id must look like CR-12.", "Use the id returned by propose_change or list_changes.")
			}
			res, err := t.backend.RehearseChange(ctx, p, in.ChangeID)
			if err != nil {
				return fail(err)
			}
			env := envelope.OK(res)
			env.NextAction = fmt.Sprintf("get_proof with change_id %s to read the evidence.", in.ChangeID)
			return env
		})
	})
}
