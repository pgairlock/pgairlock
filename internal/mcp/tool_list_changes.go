package mcp

import (
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type listChangesIn struct {
	Status string `json:"status,omitempty" jsonschema:"optional status filter, e.g. rehearsed_red"`
}

var changeStatuses = map[string]bool{
	"": true, "draft": true, "linted": true, "rehearsed_red": true, "rehearsed_amber": true, "rehearsed_green": true,
	"approved": true, "approved_with_exception": true, "rejected": true, "deployed": true, "stale": true,
}

func init() { registry = append(registry, registerListChanges) }

func registerListChanges(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "list_changes",
		Description: "List change requests of the session's project, optionally filtered by status. Read-only.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in listChangesIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			if !changeStatuses[in.Status] {
				return invalid("unknown status filter.", "Omit status or use a change request status such as rehearsed_red.")
			}
			list, err := t.backend.ListChanges(ctx, p, in.Status)
			if err != nil {
				return fail(err)
			}
			if list == nil {
				list = []ChangeSummary{}
			}
			env := envelope.OK(map[string]any{"changes": list})
			env.NextAction = "get_proof for a change to read its evidence."
			return env
		})
	})
}
