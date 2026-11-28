package mcp

import (
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

func init() { registry = append(registry, registerListAttacks) }

func registerListAttacks(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "list_attacks",
		Description: "List the attack catalog (ATK ids) with the invariant each attack checks. Read-only.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ emptyIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			attacks, err := t.backend.ListAttacks(ctx, p)
			if err != nil {
				return fail(err)
			}
			if attacks == nil {
				attacks = []AttackInfo{}
			}
			env := envelope.OK(map[string]any{"attacks": attacks})
			env.NextAction = "rehearse_change runs the attacks each statement requires."
			return env
		})
	})
}
