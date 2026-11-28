package mcp

import (
	"context"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDescribeSchemaReturnsDDLForSessionProject(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "describe_schema", nil)
	if !e.OK || !strings.Contains(string(e.Data), "CREATE TABLE public.orders") || !strings.Contains(string(e.Data), `"project":"orders-service"`) {
		t.Fatalf("got %+v %s", e, e.Data)
	}
	if fb.principal != *testPrincipal || !strings.Contains(e.NextAction, "lint_migration") {
		t.Errorf("principal=%+v next=%q", fb.principal, e.NextAction)
	}
}

// The tool takes no arguments, so an agent cannot ask for another project:
// an extra "project" argument is rejected by input validation before the backend runs.
func TestDescribeSchemaRejectsProjectArgument(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "describe_schema", Arguments: map[string]any{"project": "payments"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || len(fb.calls) != 0 {
		t.Errorf("project argument must be refused without calling the backend: isError=%v calls=%v", res.IsError, fb.calls)
	}
}
