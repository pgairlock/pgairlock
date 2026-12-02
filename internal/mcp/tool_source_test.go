package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/pgairlock/pgairlock/pkg/proof"
	"github.com/pgairlock/pgairlock/pkg/proof/render"
)

// callToolRaw is callTool for inputs the SDK may refuse by the input schema:
// then there is no envelope (nil) and the result is an error.
func callToolRaw(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (*env, *sdk.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, &sdk.CallToolResult{IsError: true}
	}
	if res.StructuredContent == nil {
		return nil, res
	}
	b, _ := json.Marshal(res.StructuredContent)
	var e env
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatalf("%s: result is not an envelope: %v", name, err)
	}
	return &e, res
}

var flywayFiles = map[string]any{"V1__t.sql": "CREATE TABLE t (a int);", "flyway.conf": "flyway.postgresql.transactional.lock=false\n"}

// #295: propose_change takes {tool, files} (path → content) besides single files.
func TestProposeChange_Source(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "propose_change", map[string]any{"title": "t", "tool": "flyway", "files": flywayFiles,
		"tool_version": "13.13.0", "pending": "after:0", "dir": "db"})
	if !e.OK {
		t.Fatalf("source proposal refused: %+v", e.Error)
	}
	in := fb.lastIn.(ProposeInput)
	want := &ProposedSource{Tool: "flyway", ToolVersion: "13.13.0", Pending: "after:0", Dir: "db",
		Files: map[string]string{"V1__t.sql": "CREATE TABLE t (a int);", "flyway.conf": "flyway.postgresql.transactional.lock=false\n"}}
	if len(in.Files) != 0 || !reflect.DeepEqual(in.Source, want) {
		t.Fatalf("backend got %+v", in)
	}
}

// Same validation as the CLI: unknown tool, bad paths, settings without a
// tool, and files of the wrong shape are refused before the backend is called.
func TestProposeChange_SourceValidation(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	for name, c := range map[string]struct {
		args map[string]any
		msg  string
	}{
		"unknown tool":      {map[string]any{"tool": "liquibase", "files": flywayFiles}, `unknown migration tool "liquibase"`},
		"absolute path":     {map[string]any{"tool": "flyway", "files": map[string]any{"/etc/V1__a.sql": "x"}}, "absolute"},
		"dotdot path":       {map[string]any{"tool": "flyway", "files": map[string]any{"../V1__a.sql": "x"}}, ".."},
		"git path":          {map[string]any{"tool": "flyway", "files": map[string]any{".git/hooks/V1__a.sql": "x"}}, ".git"},
		"no files":          {map[string]any{"tool": "flyway", "files": map[string]any{}}, "at least one file"},
		"array with tool":   {map[string]any{"tool": "flyway", "files": []map[string]any{{"name": "V1.sql", "role": "forward", "sql": "x"}}}, "path → content"},
		"object no tool":    {map[string]any{"files": flywayFiles}, "tool"},
		"settings no tool":  {map[string]any{"pending": "after:1", "files": []map[string]any{{"name": "V1.sql", "role": "forward", "sql": "x"}}}, "need tool"},
		"bad pending":       {map[string]any{"tool": "flyway", "files": flywayFiles, "pending": "latest"}, "after:<id>"},
		"parse not prisma":  {map[string]any{"tool": "flyway", "files": flywayFiles, "prisma_parse": "split"}, "prisma_parse needs tool prisma"},
		"bad dir":           {map[string]any{"tool": "flyway", "files": flywayFiles, "dir": "../up"}, "dir"},
		"file too large":    {map[string]any{"tool": "flyway", "files": map[string]any{"V1__a.sql": strings.Repeat("x", maxSQLBytes+1)}}, "larger"},
		"non-string files":  {map[string]any{"tool": "flyway", "files": map[string]any{"V1__a.sql": 1}}, "files"},
		"directory as file": {map[string]any{"tool": "flyway", "files": map[string]any{"a": "x", "a/V1__b.sql": "y"}}, "both a file and a directory"},
	} {
		args := map[string]any{"title": "x"}
		for k, v := range c.args {
			args[k] = v
		}
		e, res := callToolRaw(t, cs, "propose_change", args)
		if e == nil {
			// The input schema refused it (the SDK's own validation): still a tool error.
			if !res.IsError {
				t.Errorf("%s: accepted", name)
			}
			continue
		}
		if e.OK || e.Error == nil || e.Error.Code != "invalid_input" || !strings.Contains(e.Error.Message, c.msg) {
			t.Errorf("%s: want invalid_input containing %q, got %+v", name, c.msg, e.Error)
		}
	}
	if len(fb.calls) != 0 {
		t.Errorf("backend called with invalid input: %v", fb.calls)
	}
}

// The adapter's refusal (a SemanticsError, file and reason) reaches the agent
// as a tool error with the backend's message.
func TestProposeChange_SemanticsErrorIsToolError(t *testing.T) {
	msg := "V1__a.sql:1: cannot establish migration semantics: unknown placeholder ${x}"
	fb := &fakeBackend{err: &Error{Code: "invalid_input", Message: msg, Recovery: []string{"Fix the input and call the tool again."}}}
	cs := connect(t, fb, testPrincipal)
	e, res := callTool(t, cs, "propose_change", map[string]any{"title": "x", "tool": "flyway", "files": flywayFiles})
	if !res.IsError || e.Error == nil || e.Error.Message != msg {
		t.Fatalf("want the semantics error as a tool error, got %+v", e)
	}
}

// rehearse_change takes {tool, files} too: it proposes the source and rehearses it.
func TestRehearseChange_Source(t *testing.T) {
	fb := &fakeBackend{}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "rehearse_change", map[string]any{"tool": "flyway", "files": flywayFiles, "tool_version": "13.13.0"})
	if !e.OK || strings.Join(fb.calls, ",") != "propose,rehearse" {
		t.Fatalf("want propose then rehearse, got %v %+v", fb.calls, e)
	}
	if !strings.Contains(string(e.Data), `"change_id":"CR-7"`) {
		t.Errorf("data %s", e.Data)
	}
	for name, args := range map[string]map[string]any{
		"neither":       {},
		"both":          {"change_id": "CR-1", "tool": "flyway", "files": flywayFiles},
		"bad path":      {"tool": "flyway", "files": map[string]any{"../x": "y"}},
		"files no tool": {"files": flywayFiles},
	} {
		fb.calls = nil
		e, res := callToolRaw(t, cs, "rehearse_change", args)
		if (e != nil && (e.OK || e.Error.Code != "invalid_input")) || (e == nil && !res.IsError) || len(fb.calls) != 0 {
			t.Errorf("%s: want invalid_input without a backend call, got %+v %v", name, e, fb.calls)
		}
	}
}

// get_proof returns a v2 proof (script, no files) as JSON and as markdown.
func TestGetProof_V2(t *testing.T) {
	p := loadProof(t, "v2-red")
	fb := &fakeBackend{proofs: map[string]proof.Proof{"CR-3": p}}
	cs := connect(t, fb, testPrincipal)
	e, _ := callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-3"})
	var out struct {
		Proof map[string]json.RawMessage `json:"proof"`
	}
	if err := json.Unmarshal(e.Data, &out); err != nil || !e.OK {
		t.Fatalf("%v %+v", err, e)
	}
	var change map[string]json.RawMessage
	_ = json.Unmarshal(out.Proof["change"], &change)
	if string(out.Proof["schema"]) != `"pgairlock.proof/v2"` || change["files"] != nil || change["script_sha"] == nil {
		t.Fatalf("not a v2 proof: schema %s, change keys %v", out.Proof["schema"], keys(change))
	}
	e, _ = callTool(t, cs, "get_proof", map[string]any{"change_id": "CR-3", "format": "markdown"})
	var md struct{ Markdown string }
	if err := json.Unmarshal(e.Data, &md); err != nil || !e.OK || md.Markdown != render.Markdown(p) || !strings.Contains(md.Markdown, "V2__idx.sql") {
		t.Fatalf("markdown of a v2 proof: %+v", e)
	}
}

func keys(m map[string]json.RawMessage) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
