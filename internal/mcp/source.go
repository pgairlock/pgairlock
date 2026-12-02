package mcp

import (
	"encoding/json"
	"strings"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/migsource"
)

// sourceIn are the inputs of a migration source shared by propose_change and
// rehearse_change: {tool, files} with files as path → content (migration
// sources spec, "Contracts → MCP"). Without tool, files are single files.
type sourceIn struct {
	Files       json.RawMessage `json:"files,omitempty"`
	Tool        string          `json:"tool,omitempty"`
	ToolVersion string          `json:"tool_version,omitempty"`
	Pending     string          `json:"pending,omitempty"`
	PrismaParse string          `json:"prisma_parse,omitempty"`
	Dir         string          `json:"dir,omitempty"`
}

// sourceProps are the JSON Schema properties of sourceIn.
func sourceProps() map[string]any {
	return map[string]any{
		"files": map[string]any{
			"description": "Without tool: the migration files in execution order, role forward (V file) and optionally undo (U file). " +
				"With tool: the project's files as path → content, relative paths under a virtual root (no absolute path, '..', '.' or .git element).",
			"oneOf": []any{
				map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []any{"name", "role", "sql"},
					"properties": map[string]any{"name": map[string]any{"type": "string"}, "role": map[string]any{"type": "string"}, "sql": map[string]any{"type": "string"}}}},
				map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			},
		},
		"tool":         map[string]any{"type": "string", "description": "migration tool whose layout files are in: " + strings.Join(migsource.Tools(), ", ")},
		"tool_version": map[string]any{"type": "string", "description": "with tool: the version of the tool that runs the migrations (as --tool-version)"},
		"pending":      map[string]any{"type": "string", "description": "with tool: all (default) or after:<id>"},
		"prisma_parse": map[string]any{"type": "string", "description": "with tool prisma: split or whole, declares how Prisma's parser treats a file pgairlock cannot show it parses (the proof is at best amber)"},
		"dir":          map[string]any{"type": "string", "description": "with tool: the migrations directory under the virtual root (as --dir; default the root)"},
	}
}

func (in sourceIn) hasSettings() bool {
	return in.ToolVersion != "" || in.Pending != "" || in.PrismaParse != "" || in.Dir != ""
}

// source validates a migration source exactly as the CLI's --from/--dir
// (tool, pending, prisma-parse, paths and limits) and returns it; nil without
// tool. A non-nil envelope is the refusal.
func (in sourceIn) source() (*ProposedSource, *envelope.Envelope) {
	refuse := func(msg string) (*ProposedSource, *envelope.Envelope) {
		e := invalid(msg, "Send tool ("+strings.Join(migsource.Tools(), ", ")+") with files as {\"<path>\": \"<content>\"}, or single files without tool.")
		return nil, &e
	}
	if in.Tool == "" {
		if in.hasSettings() {
			return refuse("tool_version, pending, prisma_parse and dir need tool.")
		}
		if len(in.Files) > 0 && in.Files[0] == '{' {
			return refuse("files as path → content need tool (" + strings.Join(migsource.Tools(), ", ") + ").")
		}
		return nil, nil
	}
	var raw map[string]string
	if err := json.Unmarshal(in.Files, &raw); err != nil {
		return refuse("with tool, files must be an object path → content (strings).")
	}
	spec := migsource.Spec{Tool: in.Tool, ToolVersion: in.ToolVersion, Pending: in.Pending, PrismaParse: in.PrismaParse, Dir: in.Dir}
	if _, _, err := spec.Resolve(); err != nil {
		return refuse(err.Error() + ".")
	}
	files := make(map[string][]byte, len(raw))
	for p, body := range raw {
		files[p] = []byte(body)
	}
	if err := migsource.ValidFiles(files); err != nil {
		return refuse(err.Error() + ".")
	}
	return &ProposedSource{Tool: in.Tool, Files: raw, ToolVersion: in.ToolVersion, Pending: in.Pending, PrismaParse: in.PrismaParse, Dir: in.Dir}, nil
}
