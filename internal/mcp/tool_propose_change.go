package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/envelope"
)

type proposeChangeIn struct {
	Title string `json:"title"`
	sourceIn
}

func init() { registry = append(registry, registerProposeChange) }

// proposeSchema is the input schema of propose_change: title, and files as
// single files or, with tool, as a migration source.
func proposeSchema() map[string]any {
	props := sourceProps()
	props["title"] = map[string]any{"type": "string", "description": "one-line description of the change"}
	return map[string]any{"type": "object", "required": []any{"title", "files"}, "properties": props, "additionalProperties": false}
}

func registerProposeChange(s *sdk.Server, t *tools) {
	sdk.AddTool(s, &sdk.Tool{
		Name: "propose_change",
		Description: "Create a change request in the session's project from migration files, or from a migration tool's layout " +
			"({tool, files} with files as path → content). The change starts as draft; this tool never approves or applies anything.",
		InputSchema: proposeSchema(),
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in proposeChangeIn) (*sdk.CallToolResult, any, error) {
		return t.call(time.Now(), func(p Principal) envelope.Envelope {
			pi, refusal := proposal(in)
			if refusal != nil {
				return *refusal
			}
			cs, err := t.backend.ProposeChange(ctx, p, pi)
			if err != nil {
				return fail(err)
			}
			env := envelope.OK(cs)
			env.NextAction = fmt.Sprintf("rehearse_change with change_id %s.", cs.ID)
			return env
		})
	})
}

// proposal validates propose_change's input: single files (a forward file,
// optionally an undo file) or a migration source.
func proposal(in proposeChangeIn) (ProposeInput, *envelope.Envelope) {
	refuse := func(msg, next string) (ProposeInput, *envelope.Envelope) {
		e := invalid(msg, next)
		return ProposeInput{}, &e
	}
	if in.Title == "" {
		return refuse("title is required.", "Call propose_change with a title.")
	}
	src, refusal := in.source()
	if refusal != nil {
		return ProposeInput{}, refusal
	}
	if src != nil {
		return ProposeInput{Title: in.Title, Source: src}, nil
	}
	var files []ProposedFile
	if len(in.Files) > 0 {
		if err := json.Unmarshal(in.Files, &files); err != nil {
			return refuse("files must be a list of {name, role, sql}.", "Send each file's name, role and full SQL text.")
		}
	}
	if len(files) == 0 {
		return refuse("title and at least one file are required.", "Call propose_change with a title and the forward file.")
	}
	forward := 0
	for _, f := range files {
		switch {
		case f.Name == "" || f.SQL == "":
			return refuse("every file needs a name and sql.", "Send each file's name and full SQL text.")
		case f.Role != "forward" && f.Role != "undo":
			return refuse(fmt.Sprintf("file %s: role must be forward or undo.", f.Name), "Set role to forward for the V file and undo for the U file.")
		case len(f.SQL) > maxSQLBytes:
			return refuse(fmt.Sprintf("file %s is larger than %d bytes.", f.Name, maxSQLBytes), "Split the migration into smaller files.")
		}
		if f.Role == "forward" {
			forward++
		}
	}
	if forward == 0 {
		return refuse("a forward file is required.", "Add the forward (V) file with role forward.")
	}
	return ProposeInput{Title: in.Title, Files: files}, nil
}
