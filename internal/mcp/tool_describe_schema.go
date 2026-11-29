package mcp

import (
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

func init() { registry = append(registry, registerDescribeSchema) }

func registerDescribeSchema(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "describe_schema",
		Description: "Describe the session project's schema as DDL (tables, columns, indexes, constraints). Never returns row data or connection strings. Read-only.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, _ emptyIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			d, err := t.backend.DescribeSchema(ctx, p)
			if err != nil {
				return fail(err)
			}
			if d.Tables == nil {
				d.Tables = []string{}
			}
			env := envelope.OK(d)
			env.NextAction = "Write the migration, then lint_migration."
			return env
		})
	})
}
