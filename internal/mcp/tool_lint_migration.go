package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type lintMigrationIn struct {
	Filename string `json:"filename" jsonschema:"migration file name, e.g. V2__add_index.sql"`
	SQL      string `json:"sql" jsonschema:"full text of the migration file"`
}

func init() { registry = append(registry, registerLintMigration) }

func registerLintMigration(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "lint_migration",
		Description: "Lint one Postgres migration file for locking hazards. Returns findings with rule id, line, message and a safe alternative. Read-only.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in lintMigrationIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			if in.Filename == "" || in.SQL == "" {
				return invalid("filename and sql are required.", "Call lint_migration with the file name and its full SQL text.")
			}
			if len(in.SQL) > maxSQLBytes {
				return invalid(fmt.Sprintf("sql is larger than %d bytes.", maxSQLBytes), "Split the migration into smaller files.")
			}
			res, err := t.backend.LintMigration(ctx, p, LintInput{Filename: in.Filename, SQL: in.SQL})
			if err != nil {
				return fail(err)
			}
			if res.Findings == nil {
				res.Findings = []LintFinding{}
			}
			env := envelope.OK(res)
			if len(res.Findings) == 0 {
				env.NextAction = "propose_change with this file."
				return env
			}
			env.NextAction = "Fix the findings (see safe_alternative), then lint_migration again."
			for _, f := range res.Findings {
				if f.SafeAlternative != "" {
					env.Recovery = append(env.Recovery, fmt.Sprintf("%s line %d: %s", f.RuleID, f.Line, f.SafeAlternative))
				}
			}
			return env
		})
	})
}
