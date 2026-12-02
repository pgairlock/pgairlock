//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// flywayProject is a Flyway project with one non-transactional index build
// and the lock transaction off (no source fact).
func flywayProject(index string) map[string]any {
	return map[string]any{"tool": "flyway", "tool_version": "13.13.0", "files": map[string]any{
		"flyway.conf": "flyway.postgresql.transactional.lock=false\n",
		"V2__idx.sql": "CREATE INDEX CONCURRENTLY " + index + " ON public.customer_interactions (customer_id);",
	}}
}

func wantScriptSHA(t *testing.T, src map[string]any) string {
	t.Helper()
	files := map[string][]byte{}
	for p, b := range src["files"].(map[string]any) {
		files[p] = []byte(b.(string))
	}
	res, err := migsource.LoadFiles(migsource.Spec{Tool: "flyway", ToolVersion: "13.13.0"}, files)
	if err != nil {
		t.Fatal(err)
	}
	d, err := migsource.Describe(res)
	if err != nil {
		t.Fatal(err)
	}
	return d.ScriptSHA
}

// #295 over HTTP: create a change from a migration source, lint, rehearse,
// read the v2 proof and the source, approve, then edit one source file: the
// change goes stale and its approval is superseded.
func TestSourceChange_REST(t *testing.T) {
	w := newWorld(t)
	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")
	src := flywayProject("i1")
	r := dev.do("POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"title": "idx", "source": src})
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	var ch changeOut
	r.data(t, &ch)
	w.engine.Queue(proof.VerdictGreen)
	ch = dev.step("rehearse", dev.step("lint", ch))
	if ch.Status != "rehearsed_green" {
		t.Fatalf("status %s", ch.Status)
	}
	p := dev.proof(ch)
	if p.Proof.Schema != proof.SchemaProofV2 || p.Proof.Change.ScriptSHA != wantScriptSHA(t, src) || len(p.Proof.Change.Files) != 0 {
		t.Fatalf("proof is not the v2 proof of the source: %s %s", p.Proof.Schema, p.Proof.Change.ScriptSHA)
	}
	var sv SourceView
	dev.do("GET", fmt.Sprintf("/changes/%d/source", ch.ID), nil).data(t, &sv)
	if sv.Tool != "flyway" || len(sv.Files) != 2 || !strings.HasPrefix(sv.SHA["V2__idx.sql"], "sha256:") {
		t.Fatalf("source view %+v", sv)
	}
	r = dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, w.envA))
	if r.Status != 200 {
		t.Fatalf("approve v2: %d %s", r.Status, r.Raw)
	}
	var dec struct{ Version int64 }
	r.data(t, &dec)

	// A single file sent to a source change is refused; the source is edited instead.
	if r := dev.do("PUT", fmt.Sprintf("/changes/%d/files", ch.ID), map[string]any{"expected_version": dec.Version, "files": []any{vFile}}); r.Status != 422 {
		t.Fatalf("single files on a source change: %d %s", r.Status, r.Raw)
	}
	r = dev.do("PUT", fmt.Sprintf("/changes/%d/files", ch.ID), map[string]any{"expected_version": dec.Version, "source": flywayProject("i2")})
	if r.Status != 200 {
		t.Fatalf("edit source: %d %s", r.Status, r.Raw)
	}
	var after changeOut
	r.data(t, &after)
	if after.Status != "stale" {
		t.Fatalf("after editing a source file: %s", after.Status)
	}
}

// The adapter's refusal names the file: 422 invalid_input, nothing stored;
// a bad path is refused the same way.
func TestSourceChange_REST_Refusals(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
	for name, c := range map[string]struct {
		body map[string]any
		msg  string
	}{
		"semantics": {map[string]any{"title": "x", "source": map[string]any{"tool": "flyway", "tool_version": "13.13.0",
			"files": map[string]any{"V1__a.sql": "SELECT ${missing};"}}}, "V1__a.sql"},
		"bad path": {map[string]any{"title": "x", "source": map[string]any{"tool": "flyway", "tool_version": "13.13.0",
			"files": map[string]any{"../V1__a.sql": "SELECT 1;"}}}, ".."},
		"unknown tool": {map[string]any{"title": "x", "source": map[string]any{"tool": "liquibase", "files": map[string]any{"a.sql": "x"}}}, "liquibase"},
		"both":         {map[string]any{"title": "x", "files": []any{vFile}, "source": flywayProject("i")}, "not both"},
	} {
		r := dev.do("POST", path, c.body)
		if r.Status != 422 || !strings.Contains(r.Raw, c.msg) {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
	var list []changeOut
	dev.do("GET", path, nil).data(t, &list)
	if len(list) != 0 {
		t.Fatalf("refused sources were stored: %+v", list)
	}
}

// #295 over MCP: rehearse_change {tool, files} proposes and rehearses the
// source; get_proof returns the v2 proof; the stored manifest binds the
// script the CLI would build.
func TestSourceChange_MCP(t *testing.T) {
	w := newWorld(t)
	cs := w.mcpAgent(w.agentA)
	src := flywayProject("i1")
	w.engine.Queue(proof.VerdictGreen)
	e := mcpCall(t, cs, "rehearse_change", src)
	if !e.OK {
		t.Fatalf("rehearse_change with a source: %+v", e.Error)
	}
	var res struct {
		ChangeID string `json:"change_id"`
		Verdict  string `json:"verdict"`
	}
	mustJSON(t, e.Data, &res)
	if res.Verdict != "green" {
		t.Fatalf("verdict %s", res.Verdict)
	}
	e = mcpCall(t, cs, "get_proof", map[string]any{"change_id": res.ChangeID})
	var out struct{ Proof proof.Proof }
	mustJSON(t, e.Data, &out)
	if out.Proof.Schema != proof.SchemaProofV2 || out.Proof.Change.ScriptSHA != wantScriptSHA(t, src) {
		t.Fatalf("get_proof: %s %s", out.Proof.Schema, out.Proof.Change.ScriptSHA)
	}
	// propose_change surfaces the adapter's refusal as a tool error.
	e = mcpCall(t, cs, "propose_change", map[string]any{"title": "x", "tool": "flyway", "tool_version": "13.13.0",
		"files": map[string]any{"V1__a.sql": "SELECT ${missing};"}})
	if e.OK || e.Error == nil || e.Error.Code != "invalid_input" {
		t.Fatalf("semantics error: %+v", e)
	}
}

func mustJSON(t *testing.T, raw []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
}
