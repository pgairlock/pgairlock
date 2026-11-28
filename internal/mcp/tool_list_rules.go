package mcp

import (
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type emptyIn struct{}

func init() { registry = append(registry, registerListRules) }

func registerListRules(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "list_rules",
		Description: "List the lint rules (PGA codes) with severity and documentation links. Read-only.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ emptyIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			rules, err := t.backend.ListRules(ctx, p)
			if err != nil {
				return fail(err)
			}
			if rules == nil {
				rules = []RuleInfo{}
			}
			env := envelope.OK(map[string]any{"rules": rules})
			env.NextAction = "lint_migration to apply these rules to a file."
			return env
		})
	})
}
