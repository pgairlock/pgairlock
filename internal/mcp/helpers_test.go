package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

var testPrincipal = &Principal{TokenID: "tok_agent_1", TokenOwner: "u-dev-1", Project: "orders-service"}

// fakeBackend records calls and returns canned values.
type fakeBackend struct {
	calls     []string
	principal Principal
	err       error
	lint      LintResult
	proofs    map[string]proof.Proof
	changes   []ChangeSummary
	lastIn    any
}

func (f *fakeBackend) rec(name string, p Principal, in any) {
	f.calls = append(f.calls, name)
	f.principal = p
	f.lastIn = in
}

func (f *fakeBackend) LintMigration(_ context.Context, p Principal, in LintInput) (LintResult, error) {
	f.rec("lint", p, in)
	return f.lint, f.err
}
func (f *fakeBackend) ProposeChange(_ context.Context, p Principal, in ProposeInput) (ChangeSummary, error) {
	f.rec("propose", p, in)
	return ChangeSummary{ID: "CR-7", Title: in.Title, Status: "draft"}, f.err
}
func (f *fakeBackend) RehearseChange(_ context.Context, p Principal, id string) (RehearsalResult, error) {
	f.rec("rehearse", p, id)
	return RehearsalResult{ChangeID: id, Status: "rehearsed_red", Verdict: "red", ProofDigest: "sha256:" + string(bytes.Repeat([]byte("a"), 64))}, f.err
}
func (f *fakeBackend) GetProof(_ context.Context, p Principal, id string) (proof.Proof, error) {
	f.rec("get_proof", p, id)
	if f.err != nil {
		return proof.Proof{}, f.err
	}
	pr, ok := f.proofs[id]
	if !ok {
		return proof.Proof{}, &Error{Code: "not_found", Message: "change request not found"}
	}
	return pr, nil
}
func (f *fakeBackend) ListChanges(_ context.Context, p Principal, status string) ([]ChangeSummary, error) {
	f.rec("list_changes", p, status)
	return f.changes, f.err
}
func (f *fakeBackend) ListRules(_ context.Context, p Principal) ([]RuleInfo, error) {
	f.rec("list_rules", p, nil)
	return []RuleInfo{{ID: "PGA001", Title: "index without CONCURRENTLY", Severity: "error", HelpURI: "https://pgairlock.dev/docs/rules/PGA001"}}, f.err
}
func (f *fakeBackend) ListAttacks(_ context.Context, p Principal) ([]AttackInfo, error) {
	f.rec("list_attacks", p, nil)
	return []AttackInfo{{ID: "ATK-005b", Title: "blocked writes", Invariant: "write_stall_budget", HelpURI: "https://pgairlock.dev/docs/attacks/ATK-005b"}}, f.err
}
func (f *fakeBackend) DescribeSchema(_ context.Context, p Principal) (SchemaDescription, error) {
	f.rec("describe_schema", p, nil)
	return SchemaDescription{Project: p.Project, Tables: []string{"public.orders"}, DDL: "CREATE TABLE public.orders (id bigint primary key);"}, f.err
}

func loadProof(t *testing.T, verdict string) proof.Proof {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "schema", "examples", "proof-"+verdict+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var p proof.Proof
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// connect starts the server in memory and returns a client session.
func connect(t *testing.T, b Backend, p *Principal) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := sdk.NewInMemoryTransports()
	ss, err := New(b, Config{Principal: p}).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// env is the decoded envelope of a tool result.
type env struct {
	OK          bool            `json:"ok"`
	Data        json.RawMessage `json:"data"`
	Error       *struct{ Code, Message string }
	NextAction  string   `json:"next_action"`
	Recovery    []string `json:"recovery"`
	Hints       []string `json:"hints"`
	Diagnostics struct {
		RequestID string `json:"request_id"`
	} `json:"diagnostics"`
}

func callTool(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (env, *sdk.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var e env
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatalf("%s: result is not an envelope: %v (%s)", name, err, b)
	}
	if e.Diagnostics.RequestID == "" {
		t.Errorf("%s: envelope without diagnostics.request_id", name)
	}
	if res.IsError == e.OK {
		t.Errorf("%s: IsError=%v must be the opposite of ok=%v", name, res.IsError, e.OK)
	}
	return e, res
}

func wantCode(t *testing.T, e env, code string) {
	t.Helper()
	if e.OK || e.Error == nil || e.Error.Code != code {
		t.Fatalf("want error %s, got ok=%v error=%+v", code, e.OK, e.Error)
	}
	if e.NextAction == "" && len(e.Recovery) == 0 {
		t.Errorf("error %s must carry next_action or recovery", code)
	}
}
