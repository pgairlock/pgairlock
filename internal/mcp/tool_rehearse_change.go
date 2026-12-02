package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type changeIDIn struct {
	ChangeID string `json:"change_id" jsonschema:"change request id, e.g. CR-12"`
}

type rehearseChangeIn struct {
	ChangeID string `json:"change_id,omitempty"`
	Title    string `json:"title,omitempty"`
	sourceIn
}

func init() { registry = append(registry, registerRehearseChange) }

func rehearseSchema() map[string]any {
	props := sourceProps()
	props["change_id"] = map[string]any{"type": "string", "description": "change request id, e.g. CR-12; omit when sending {tool, files}"}
	props["title"] = map[string]any{"type": "string", "description": "with {tool, files}: title of the change request it creates"}
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
}

func registerRehearseChange(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "rehearse_change",
		Description: "Rehearse a change request on a fresh clone of the lab template under a synthetic workload, run the required attacks and produce a Change Proof. " +
			"Give change_id, or a migration tool's layout ({tool, files}, as propose_change), which is proposed as a new change request and rehearsed. Never touches production.",
		InputSchema: rehearseSchema(),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in rehearseChangeIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			id := in.ChangeID
			switch {
			case id != "" && (in.Tool != "" || len(in.Files) > 0 || in.hasSettings()):
				return invalid("send change_id or {tool, files}, not both.", "Rehearse an existing change by change_id, or send a migration source without change_id.")
			case id == "" && in.Tool == "":
				return invalid("change_id, or tool with files, is required.", "Use the id returned by propose_change or list_changes, or send {tool, files}.")
			case id != "" && !changeIDPattern.MatchString(id):
				return invalid("change_id must look like CR-12.", "Use the id returned by propose_change or list_changes.")
			}
			if id == "" {
				title := in.Title
				if title == "" {
					title = "Rehearse " + in.Tool + " migrations"
				}
				pi, refusal := proposal(proposeChangeIn{Title: title, sourceIn: in.sourceIn})
				if refusal != nil {
					return *refusal
				}
				cs, err := t.backend.ProposeChange(ctx, p, pi)
				if err != nil {
					return fail(err)
				}
				id = cs.ID
			}
			res, err := t.backend.RehearseChange(ctx, p, id)
			if err != nil {
				env := fail(err)
				if in.ChangeID == "" {
					env.Recovery = append(env.Recovery, fmt.Sprintf("The source was proposed as %s; rehearse_change with change_id %s retries it.", id, id))
				}
				return env
			}
			env := envelope.OK(res)
			env.NextAction = fmt.Sprintf("get_proof with change_id %s to read the evidence.", strings.TrimSpace(id))
			return env
		})
	})
}
