//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// bearerRT adds a bearer token (and optionally a session cookie) to every MCP request.
type bearerRT struct{ bearer, cookie, csrf string }

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+b.bearer)
	}
	if b.cookie != "" {
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: b.cookie})
		r.Header.Set(csrfHeader, b.csrf)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (w *world) mcpConnect(rt bearerRT) (*sdk.ClientSession, error) {
	return sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(),
		&sdk.StreamableClientTransport{Endpoint: w.srv.URL + MCPPath, HTTPClient: &http.Client{Transport: rt}}, nil)
}

func (w *world) mcpAgent(token string) *sdk.ClientSession {
	w.t.Helper()
	cs, err := w.mcpConnect(bearerRT{bearer: token})
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { cs.Close() })
	return cs
}

// agentToken mints an agent:propose token for project, owned by owner.
func (w *world) agentToken(owner store.User, project store.Project, scope string) string {
	w.t.Helper()
	value, h, err := auth.NewToken()
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.st.CreateToken(context.Background(), store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:test"},
		store.TokenInput{OwnerID: owner.ID, ProjectID: project.ID, Scope: scope, Name: "mcp", Hash: h, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		w.t.Fatal(err)
	}
	return value
}

type mcpEnv struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct{ Code string }
}

func mcpCall(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) mcpEnv {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var e mcpEnv
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatalf("%s: not an envelope: %s", name, raw)
	}
	return e
}

func (e mcpEnv) code() string {
	if e.Error == nil {
		return ""
	}
	return e.Error.Code
}

// An agent:propose token proposes, lints, rehearses and reads proofs of its
// own project over MCP; the change is authored by the token and audited.
func TestMCP_AgentTokenProposesAndReadsOwnProject(t *testing.T) {
	w := newWorld(t)
	foreign := w.login("dev@a.test").createChange(w.pa2.ID) // same team, other project
	cs := w.mcpAgent(w.agentA)

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	if got := strings.Join(names, ","); got != "describe_schema,get_proof,lint_migration,list_attacks,list_changes,list_rules,propose_change,rehearse_change" {
		t.Fatalf("tools = %s", got)
	}

	if e := mcpCall(t, cs, "lint_migration", map[string]any{"filename": "V2__idx.sql", "sql": "CREATE INDEX i ON t (c);"}); !e.OK || !strings.Contains(string(e.Data), "PGA001") {
		t.Fatalf("lint_migration: %+v %s", e.Error, e.Data)
	}
	e := mcpCall(t, cs, "propose_change", map[string]any{"title": "index", "files": []any{map[string]any{"name": "V2__idx.sql", "role": "forward",
		"sql": "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON public.customer_interactions (customer_id);"}}})
	var sum struct{ ID, Status string }
	if err := json.Unmarshal(e.Data, &sum); err != nil || !e.OK || sum.Status != "draft" {
		t.Fatalf("propose_change: %+v %s", e.Error, e.Data)
	}
	w.engine.Queue(proof.VerdictGreen)
	if e := mcpCall(t, cs, "rehearse_change", map[string]any{"change_id": sum.ID}); !e.OK || !strings.Contains(string(e.Data), `"verdict":"green"`) {
		t.Fatalf("rehearse_change: %+v %s", e.Error, e.Data)
	}
	if e := mcpCall(t, cs, "get_proof", map[string]any{"change_id": sum.ID}); !e.OK || !strings.Contains(string(e.Data), `"verdict":"green"`) {
		t.Fatalf("get_proof: %+v %s", e.Error, e.Data)
	}
	e = mcpCall(t, cs, "list_changes", map[string]any{})
	if !e.OK || !strings.Contains(string(e.Data), `"`+sum.ID+`"`) || strings.Contains(string(e.Data), fmt.Sprintf(`"CR-%d"`, foreign.ID)) {
		t.Fatalf("list_changes must list exactly the token's project: %s", e.Data)
	}
	// The test engine cannot describe a schema: the tool says so instead of guessing.
	if e := mcpCall(t, cs, "describe_schema", map[string]any{}); e.OK || e.code() != "environment" {
		t.Errorf("describe_schema without a schema engine: ok=%v code=%q", e.OK, e.code())
	}
	for _, tool := range []string{"list_rules", "list_attacks"} {
		if e := mcpCall(t, cs, tool, map[string]any{}); !e.OK || len(e.Data) < 10 {
			t.Errorf("%s: %+v %s", tool, e.Error, e.Data)
		}
	}

	var id int64
	fmt.Sscanf(sum.ID, "CR-%d", &id)
	c, err := w.st.GetChange(context.Background(), id)
	if err != nil || c.ProjectID != w.pa.ID || c.AuthorToken == nil || *c.AuthorToken != w.agentAID || c.Status != "rehearsed_green" {
		t.Fatalf("stored change = %+v, %v", c, err)
	}
	entries, err := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: w.pa.ID})
	if err != nil {
		t.Fatal(err)
	}
	byAgent := 0
	for _, a := range entries {
		if a.ActorToken != nil && *a.ActorToken == w.agentAID && a.ChangeID != nil && *a.ChangeID == id {
			byAgent++
			if a.RequestID == "" {
				t.Errorf("audit %s by the agent has no request id", a.Action)
			}
		}
	}
	if byAgent < 3 { // create, lint, rehearse
		t.Errorf("audit rows by the agent token for %s = %d, want create, lint and rehearse", sum.ID, byAgent)
	}
}

// A token of another project, in the same team or another one, gets
// not_found for a change it cannot see, exactly like a missing id; approve is
// not a tool at all.
func TestMCP_OtherProjectNotFoundAndNoApprove(t *testing.T) {
	w := newWorld(t)
	ch, _ := w.greenChange(w.login("dev@a.test"), w.pa.ID)
	id := fmt.Sprintf("CR-%d", ch.ID)
	for name, tok := range map[string]string{
		"same team, other project": w.agentToken(w.dbaA, w.pa2, store.ScopeAgentPropose),
		"other team":               w.agentToken(w.dbaB, w.pb, store.ScopeAgentPropose),
	} {
		cs := w.mcpAgent(tok)
		for _, tool := range []string{"get_proof", "rehearse_change"} {
			for _, target := range []string{id, "CR-999999"} {
				if e := mcpCall(t, cs, tool, map[string]any{"change_id": target}); e.OK || e.code() != "not_found" {
					t.Errorf("%s: %s %s = ok=%v code=%q, want not_found", name, tool, target, e.OK, e.code())
				}
			}
		}
		if e := mcpCall(t, cs, "list_changes", map[string]any{}); !e.OK || strings.Contains(string(e.Data), `"`+id+`"`) {
			t.Errorf("%s: list_changes shows a foreign change: %s", name, e.Data)
		}
	}

	cs := w.mcpAgent(w.agentA) // owned by a DBA of the change's team
	for _, tool := range []string{"approve_change", "approve", "reject_change", "apply_change"} {
		if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: map[string]any{"change_id": id}}); err == nil {
			t.Errorf("tool %s must not exist", tool)
		}
	}
	if c, _ := w.st.GetChange(context.Background(), ch.ID); c.Status != "rehearsed_green" {
		t.Errorf("status = %s, want rehearsed_green", c.Status)
	}
}

// Only agent:propose tokens reach the MCP tools: no credentials, a console
// session, a human token and a revoked agent token are 401.
func TestMCP_RefusesNonAgentPrincipals(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	var session string
	u, _ := url.Parse(w.srv.URL)
	for _, c := range dev.http.Jar.Cookies(u) {
		if c.Name == auth.SessionCookieName {
			session = c.Value
		}
	}
	revoked := w.agentToken(w.devA, w.pa, store.ScopeAgentPropose)
	rt, err := w.st.TokenByHash(context.Background(), auth.HashToken(revoked))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.st.RevokeToken(context.Background(), store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:test"}, rt.ID); err != nil {
		t.Fatal(err)
	}
	for name, cred := range map[string]bearerRT{
		"none":          {},
		"session":       {cookie: session, csrf: dev.csrf},
		"human token":   {bearer: w.agentToken(w.devA, w.pa, store.ScopeHuman)},
		"revoked agent": {bearer: revoked},
	} {
		if cs, err := w.mcpConnect(cred); err == nil {
			cs.Close()
			t.Errorf("%s: MCP session opened, want 401", name)
		}
		req, _ := http.NewRequest(http.MethodPost, w.srv.URL+MCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := (&http.Client{Transport: cred}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: POST %s = %d, want 401", name, MCPPath, resp.StatusCode)
		}
	}
}
