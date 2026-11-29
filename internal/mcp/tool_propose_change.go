package mcp

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type proposeChangeIn struct {
	Title string         `json:"title" jsonschema:"one-line description of the change"`
	Files []ProposedFile `json:"files" jsonschema:"migration files in execution order: role forward (V file) and optionally undo (U file)"`
}

func init() { registry = append(registry, registerProposeChange) }

func registerProposeChange(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name:        "propose_change",
		Description: "Create a change request in the session's project from migration files. The change starts as draft; this tool never approves or applies anything.",
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proposeChangeIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			if in.Title == "" || len(in.Files) == 0 {
				return invalid("title and at least one file are required.", "Call propose_change with a title and the forward file.")
			}
			forward := 0
			for _, f := range in.Files {
				switch {
				case f.Name == "" || f.SQL == "":
					return invalid("every file needs a name and sql.", "Send each file's name and full SQL text.")
				case f.Role != "forward" && f.Role != "undo":
					return invalid(fmt.Sprintf("file %s: role must be forward or undo.", f.Name), "Set role to forward for the V file and undo for the U file.")
				case len(f.SQL) > maxSQLBytes:
					return invalid(fmt.Sprintf("file %s is larger than %d bytes.", f.Name, maxSQLBytes), "Split the migration into smaller files.")
				}
				if f.Role == "forward" {
					forward++
				}
			}
			if forward == 0 {
				return invalid("a forward file is required.", "Add the forward (V) file with role forward.")
			}
			cs, err := t.backend.ProposeChange(ctx, p, ProposeInput{Title: in.Title, Files: in.Files})
			if err != nil {
				return fail(err)
			}
			env := envelope.OK(cs)
			env.NextAction = fmt.Sprintf("rehearse_change with change_id %s.", cs.ID)
			return env
		})
	})
}
