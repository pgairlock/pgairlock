package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/mcp"
)

// forbiddenTool matches tool names that would give an agent a decision the
// propose-only server must not offer. Generation fails if one appears.
var forbiddenTool = regexp.MustCompile(`(?i)approv|apply|token|role|budget|grant|admin`)

// mcpTools lists the tools and the server instructions, read from the server
// over an in-memory transport exactly as a client sees them.
func mcpTools() ([]*sdk.Tool, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, ct := sdk.NewInMemoryTransports()
	server := mcp.New(nil, mcp.Config{})
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return nil, "", err
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "docsgen", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		return nil, "", err
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	tools := res.Tools
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return tools, cs.InitializeResult().Instructions, nil
}

func mcpPages(string) (map[string]string, error) {
	tools, instructions, err := mcpTools()
	if err != nil {
		return nil, err
	}
	pages := map[string]string{}
	var b strings.Builder
	b.WriteString(frontmatter("MCP tools", "The propose-only MCP tools, generated from the server.", 0))
	b.WriteString(banner)
	b.WriteString("Generated from the tool registry in `internal/mcp`, as a client lists it. Start the server with [`pgairlock mcp`](" + pageLink("reference/cli/mcp") + "); setup for coding agents is in the [MCP guide](" + pageLink("mcp") + "). Every result is the shared [JSON envelope](" + pageLink("reference/cli") + "#json-envelope).\n\n")
	b.WriteString("## What an agent cannot do\n\n")
	var names []string
	for _, t := range tools {
		if forbiddenTool.MatchString(t.Name) {
			return nil, fmt.Errorf("MCP tool %s looks like an approve, apply or management capability; the server is propose-only", t.Name)
		}
		names = append(names, code(t.Name))
	}
	fmt.Fprintf(&b, "The server registers exactly these %d tools: %s. None of them approves or applies a change, or manages tokens, roles or budgets; the generator fails if a tool with such a name appears. Approval happens outside MCP, in the console.\n\n", len(tools), strings.Join(names, ", "))
	b.WriteString("## Tools\n\n")
	var rows [][]string
	for _, t := range tools {
		rows = append(rows, []string{fmt.Sprintf("[%s](%s)", code(t.Name), pageLink("reference/mcp/"+toolSlug(t.Name))), readOnly(t), inline(firstSentence(t.Description))})
	}
	b.WriteString(table([]string{"Tool", "Read-only", "What it does"}, rows))
	b.WriteString("\n## Server instructions\n\nSent to every client at initialization:\n\n" + fence("text", instructions))
	pages["mcp/index.md"] = b.String()

	for i, t := range tools {
		var p strings.Builder
		p.WriteString(frontmatter(t.Name, firstSentence(t.Description), i+1))
		p.WriteString(banner)
		p.WriteString(para(t.Description) + "\n\n")
		fmt.Fprintf(&p, "Read-only: %s.\n\n", readOnly(t))
		raw, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, err
		}
		var s schemaNode
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		p.WriteString("## Input\n\n" + schemaTable(&s))
		pretty, err := json.MarshalIndent(t.InputSchema, "", "  ")
		if err != nil {
			return nil, err
		}
		p.WriteString("\nInput schema:\n\n" + fence("json", string(pretty)))
		p.WriteString("\n## Output\n\n")
		if t.OutputSchema != nil {
			raw, _ := json.Marshal(t.OutputSchema)
			var o schemaNode
			if err := json.Unmarshal(raw, &o); err != nil {
				return nil, err
			}
			p.WriteString(schemaTable(&o) + "\n")
		}
		p.WriteString("The result is the shared [JSON envelope](" + pageLink("reference/cli") + "#json-envelope): `data` on success, `error` with `next_action` and `recovery` on failure.\n")
		pages["mcp/"+toolSlug(t.Name)+".md"] = p.String()
	}
	return pages, nil
}

// toolSlug is the page name of a tool: Starlight slugs use hyphens.
func toolSlug(name string) string { return strings.ReplaceAll(name, "_", "-") }

func readOnly(t *sdk.Tool) string {
	if t.Annotations != nil && t.Annotations.ReadOnlyHint {
		return "yes"
	}
	return "no"
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}
