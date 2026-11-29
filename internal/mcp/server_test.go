package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

var allTools = []string{
	"describe_schema", "get_proof", "lint_migration", "list_attacks",
	"list_changes", "list_rules", "propose_change", "rehearse_change",
}

func TestToolListIsExactlyProposeOnly(t *testing.T) {
	cs := connect(t, &fakeBackend{}, testPrincipal)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		for _, forbidden := range []string{"approve", "apply", "token", "role", "budget", "deploy", "admin", "reject", "exception"} {
			if strings.Contains(strings.ToLower(tool.Name), forbidden) {
				t.Errorf("tool %q must not exist on the propose-only MCP surface", tool.Name)
			}
		}
		if tool.Description == "" {
			t.Errorf("tool %s has no description", tool.Name)
		}
	}
	sort.Strings(names)
	if strings.Join(names, ",") != strings.Join(allTools, ",") {
		t.Errorf("tools = %v, want exactly %v", names, allTools)
	}
}

func TestInstructionsDescribeWorkflowAndLimits(t *testing.T) {
	for _, want := range []string{"propose_change", "rehearse_change", "get_proof", "cannot approve", "evidence from this workload on this clone"} {
		if !strings.Contains(Instructions, want) {
			t.Errorf("instructions must mention %q", want)
		}
	}
}

// Without a principal every tool refuses and the backend is never called.
func TestEveryToolRefusesWithoutPrincipal(t *testing.T) {
	for _, p := range []*Principal{nil, {TokenOwner: "u-1"}, {Project: "p"}} {
		fb := &fakeBackend{}
		cs := connect(t, fb, p)
		args := map[string]map[string]any{
			"get_proof":       {"change_id": "CR-1"},
			"rehearse_change": {"change_id": "CR-1"},
			"lint_migration":  {"filename": "V1__a.sql", "sql": "select 1"},
			"propose_change":  {"title": "x", "files": []map[string]any{{"name": "V1__a.sql", "role": "forward", "sql": "select 1"}}},
		}
		for _, name := range allTools {
			e, _ := callTool(t, cs, name, args[name])
			wantCode(t, e, "unauthorized")
		}
		if len(fb.calls) != 0 {
			t.Errorf("backend called without principal: %v", fb.calls)
		}
	}
}

func TestBackendErrorsDoNotLeakInternals(t *testing.T) {
	fb := &fakeBackend{err: errors.New("dial tcp postgres://admin:secret@10.0.0.1/db: refused")}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "list_rules", nil)
	wantCode(t, e, "environment")
	if strings.Contains(e.Error.Message, "secret") || strings.Contains(e.Error.Message, "postgres://") {
		t.Errorf("internal error text leaked: %q", e.Error.Message)
	}
}

type staticAuth struct {
	p   Principal
	err error
}

func (a staticAuth) Authenticate(*http.Request) (Principal, error) { return a.p, a.err }

func TestHTTPRequiresAuthenticatedPrincipal(t *testing.T) {
	srv := httptest.NewServer(HTTPHandler(&fakeBackend{}, staticAuth{err: errors.New("no token")}, nil))
	defer srv.Close()
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request: status %d, want 401", resp.StatusCode)
	}
}

func TestHTTPServesToolsForPrincipal(t *testing.T) {
	fb := &fakeBackend{}
	srv := httptest.NewServer(HTTPHandler(fb, staticAuth{p: *testPrincipal}, nil))
	defer srv.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).
		Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	e, _ := callTool(t, cs, "describe_schema", nil)
	if !e.OK || fb.principal != *testPrincipal {
		t.Fatalf("HTTP call did not run as the authenticated principal: ok=%v principal=%+v", e.OK, fb.principal)
	}
}
