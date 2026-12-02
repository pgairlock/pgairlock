//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// openAPIOp is one operation of the generated OpenAPI document.
type openAPIOp struct {
	method, path string
	op           map[string]any
}

func (o openAPIOp) key() string { return o.method + " " + o.path }

// openAPIDoc returns the server's OpenAPI document (the one api/openapi.json
// is generated from; TestOpenAPI_NoDrift keeps them equal) as plain JSON.
func openAPIDoc(t *testing.T) map[string]any {
	t.Helper()
	b, err := json.Marshal(New(nil, Options{}).OpenAPI())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// Path item keys of OpenAPI 3.1: the eight methods, and metadata.
var (
	testedMethods    = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	untestedMethods  = map[string]bool{"head": true, "options": true, "trace": true}
	pathItemMetadata = map[string]bool{"summary": true, "description": true, "servers": true, "parameters": true, "$ref": true}
)

// openAPIOps enumerates every operation. A method this test does not exercise
// (head, options, trace) or an unknown path item key fails the test, so the
// route list can never silently miss an operation.
func openAPIOps(t *testing.T, doc map[string]any) []openAPIOp {
	t.Helper()
	var out []openAPIOp
	for path, item := range doc["paths"].(map[string]any) {
		for key, op := range item.(map[string]any) {
			switch {
			case testedMethods[key]:
				out = append(out, openAPIOp{strings.ToUpper(key), path, op.(map[string]any)})
			case untestedMethods[key]:
				t.Errorf("%s %s: method not supported by this test; add expectations for it", strings.ToUpper(key), path)
			case pathItemMetadata[key] || strings.HasPrefix(key, "x-"):
			default:
				t.Errorf("%s: unknown path item key %q", path, key)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path+out[i].method < out[j].path+out[j].method })
	return out
}

// sampleValue builds a minimal valid value for a JSON schema: every required
// property, enums take their first value, numbers their minimum, strings their
// minimum length, arrays their minimum item count.
func sampleValue(doc map[string]any, s map[string]any) any {
	if ref, ok := s["$ref"].(string); ok {
		name := ref[strings.LastIndex(ref, "/")+1:]
		return sampleValue(doc, doc["components"].(map[string]any)["schemas"].(map[string]any)[name].(map[string]any))
	}
	if enum, ok := s["enum"].([]any); ok && len(enum) > 0 {
		return enum[0]
	}
	typ, _ := s["type"].(string)
	if types, ok := s["type"].([]any); ok && len(types) > 0 {
		typ, _ = types[0].(string)
	}
	switch typ {
	case "object":
		obj := map[string]any{}
		props, _ := s["properties"].(map[string]any)
		req, _ := s["required"].([]any)
		for _, r := range req {
			name := r.(string)
			if p, ok := props[name].(map[string]any); ok {
				obj[name] = sampleValue(doc, p)
			}
		}
		return obj
	case "array":
		n := 0
		if m, ok := s["minItems"].(float64); ok {
			n = int(m)
		}
		items := make([]any, 0, n)
		for range n {
			items = append(items, sampleValue(doc, s["items"].(map[string]any)))
		}
		return items
	case "integer", "number":
		if m, ok := s["minimum"].(float64); ok {
			return m
		}
		return 1
	case "boolean":
		return false
	default: // string
		if s["format"] == "email" {
			return "nobody@x.test"
		}
		n := 1
		if m, ok := s["minLength"].(float64); ok && int(m) > n {
			n = int(m)
		}
		return strings.Repeat("x", n)
	}
}

// request builds the concrete path (path and required query parameters) and
// body of op for the given resource ids. A path parameter the test does not
// know how to fill fails the test, so a new resource kind needs a decision here.
func (o openAPIOp) request(t *testing.T, doc map[string]any, r ids) (string, any) {
	t.Helper()
	path := o.path
	var query []string
	params, _ := o.op["parameters"].([]any)
	for _, p := range params {
		pm := p.(map[string]any)
		name, in := pm["name"].(string), pm["in"].(string)
		switch in {
		case "path":
			var v string
			switch {
			case name == "invariant":
				v = r.doomedBudget
				if v == "" {
					v = budgetKey
				}
			case name != "id":
				t.Fatalf("%s: no id source for path parameter {%s}", o.key(), name)
			case strings.HasPrefix(o.path, "/projects/"):
				v = strconv.FormatInt(r.project, 10)
			case strings.HasPrefix(o.path, "/changes/"):
				v = strconv.FormatInt(r.change, 10)
			case strings.HasPrefix(o.path, "/connections/"):
				v = strconv.FormatInt(r.connection, 10)
			case strings.HasPrefix(o.path, "/tokens/"):
				v = strconv.FormatInt(r.token, 10)
			default:
				t.Fatalf("%s: no id source for {id}", o.key())
			}
			path = strings.Replace(path, "{"+name+"}", url.PathEscape(v), 1)
		case "query":
			if req, _ := pm["required"].(bool); req {
				query = append(query, name+"="+url.QueryEscape(fmt.Sprint(sampleValue(doc, pm["schema"].(map[string]any)))))
			}
		}
	}
	if len(query) > 0 {
		path += "?" + strings.Join(query, "&")
	}
	var body any
	if rb, ok := o.op["requestBody"].(map[string]any); ok {
		schema := rb["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		body = sampleValue(doc, schema)
	}
	return path, body
}

// agentExpect is what an agent:propose token of project PA gets on its own
// project: a 2xx (the positive control) or a 403 with its documented code.
// setup returns the ids to call with (fresh fixtures for mutations) and,
// optionally, a body that replaces the sampled one.
type agentExpect struct {
	status int
	code   string
	setup  func(t *testing.T) (ids, any)
}

// #39, Z-AC1/Z-AC2/Z-AC3/Z-AC5/Z-AC5b/Z-AC11: every operation of the OpenAPI
// document, called with an agent:propose token of project PA (team A):
//   - with ids of another project of its team (PA2) and of another team (PB):
//     404 not_found, no data, none of that project's identifiers;
//   - on its own project: the expected code from the table below, a 2xx for
//     each allowed action (so a handler that always answers 404 fails), and a
//     403 with its code for each forbidden one, recorded as a denied audit row.
//
// An operation without a table entry, an unknown path parameter, or a method
// the test does not exercise fails the test, so new routes cannot go untested.
func TestAgentToken_EveryRouteFromOpenAPI(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	devA, devB := w.login("dev@a.test"), w.login("dev@b.test")
	agent := w.token(w.agentA)
	own := w.teamIDs(t, devA, w.pa.ID, w.devA)
	foreign := map[string]ids{
		"same team, other project": w.teamIDs(t, devA, w.pa2.ID, w.devA),
		"other team":               w.teamIDs(t, devB, w.pb.ID, w.devB),
	}
	secrets := []string{w.pa2.Name, w.pb.Name, `"project_id":` + strconv.FormatInt(w.pa2.ID, 10), `"project_id":` + strconv.FormatInt(w.pb.ID, 10)}

	ownIDs := func(*testing.T) (ids, any) { return own, nil }
	// Fixture steps fail the subtest that needs them (the harness helpers fail
	// the parent test, which would hide which operation broke).
	call := func(t *testing.T, c *client, want int, method, path string, body any) changeOut {
		t.Helper()
		resp := c.do(method, path, body)
		if resp.Status != want {
			t.Fatalf("fixture: %s %s = %d %s", method, path, resp.Status, resp.Raw)
		}
		var out changeOut
		if err := json.Unmarshal(resp.Env.Data, &out); err != nil {
			t.Fatalf("fixture: %s %s: %v", method, path, err)
		}
		return out
	}
	create := func(t *testing.T, c *client) changeOut {
		return call(t, c, 201, "POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"title": "fixture", "files": []any{vFile}})
	}
	step := func(t *testing.T, c *client, action string, ch changeOut) changeOut {
		return call(t, c, 200, "POST", fmt.Sprintf("/changes/%d/%s", ch.ID, action), map[string]any{"expected_version": ch.Version})
	}
	// agentDraft: a fresh draft the agent authored (author_owner = its owner), version 1.
	agentDraft := func(t *testing.T) (ids, any) {
		r := own
		r.change = create(t, agent).ID
		return r, nil
	}
	rehearsed := func(t *testing.T) (ids, any) {
		r := own
		w.engine.Queue(proof.VerdictGreen)
		r.change = step(t, devA, "rehearse", step(t, devA, "lint", create(t, devA))).ID
		return r, nil
	}
	forbidden := func(code string) agentExpect { return agentExpect{403, code, ownIDs} }
	scope := forbidden("scope_denied")
	noApprove := agentExpect{403, "agent_tokens_cannot_approve", rehearsed}
	expect := map[string]agentExpect{
		"PATCH /projects/{id}":                      scope,
		"DELETE /projects/{id}":                     scope,
		"GET /projects/{id}":                        {200, "", ownIDs},
		"GET /projects/{id}/budgets":                {200, "", ownIDs},
		"PUT /projects/{id}/budgets/{invariant}":    scope,
		"DELETE /projects/{id}/budgets/{invariant}": scope,
		"GET /projects/{id}/changes":                {200, "", ownIDs},
		// The schema allows files or a source, so the minimal schema body has neither: send a V file.
		"POST /projects/{id}/changes": {201, "", func(*testing.T) (ids, any) {
			return own, map[string]any{"title": "x", "files": []any{vFile}}
		}},
		"GET /projects/{id}/connections":  scope,
		"POST /projects/{id}/connections": scope,
		"POST /projects/{id}/tokens":      scope,
		"GET /projects/{id}/audit":        scope,
		"GET /changes/{id}":               {200, "", ownIDs},
		"GET /changes/{id}/files":         {200, "", ownIDs},
		"GET /changes/{id}/source":        {200, "", ownIDs},
		"GET /changes/{id}/proof":         {200, "", rehearsed},
		"PATCH /changes/{id}":             {200, "", agentDraft},
		"PUT /changes/{id}/files": {200, "", func(t *testing.T) (ids, any) {
			r, _ := agentDraft(t)
			return r, map[string]any{"expected_version": 1, "files": []any{vFile}}
		}},
		"POST /changes/{id}/lint": {200, "", agentDraft},
		"POST /changes/{id}/rehearse": {200, "", func(t *testing.T) (ids, any) {
			r, _ := agentDraft(t)
			linted := step(t, agent, "lint", changeOut{ID: r.change, Version: 1})
			w.engine.Queue(proof.VerdictGreen)
			return r, map[string]any{"expected_version": linted.Version}
		}},
		"DELETE /changes/{id}":                      scope,
		"POST /changes/{id}/approve":                noApprove,
		"POST /changes/{id}/approve-with-exception": noApprove,
		"POST /changes/{id}/reject":                 noApprove,
		"PATCH /connections/{id}":                   scope,
		"DELETE /connections/{id}":                  scope,
		"DELETE /tokens/{id}":                       scope,
		// Routes without a resource id (authz spec, non-resource pipeline): an
		// agent token outside its allowlist gets 403 scope_denied before
		// routing. Listing its own project and reading its own identity
		// (GET /me, outside the matrix) are allowed.
		"GET /projects":            {200, "", ownIDs},
		"GET /me":                  {200, "", ownIDs},
		"POST /projects":           scope,
		"POST /sessions":           scope,
		"DELETE /sessions/current": scope,
	}

	// deniedRows counts the agent token's denied audit rows with code.
	deniedRows := func(t *testing.T, code string) int {
		t.Helper()
		es, err := w.st.Audit(ctx, store.AuditFilter{})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range es {
			if e.Result == "denied" && e.ErrorCode == code && e.ActorToken != nil && *e.ActorToken == w.agentAID {
				n++
			}
		}
		return n
	}

	doc := openAPIDoc(t)
	ops := openAPIOps(t, doc)
	seen := map[string]bool{}
	resourceRoutes := 0
	for _, o := range ops {
		seen[o.key()] = true
		e, ok := expect[o.key()]
		if !ok {
			t.Errorf("%s: no expectation for an agent token; add one", o.key())
			continue
		}
		t.Run(o.key(), func(t *testing.T) {
			if strings.Contains(o.path, "{") {
				resourceRoutes++
				for name, r := range foreign {
					path, body := o.request(t, doc, r)
					resp := agent.do(o.method, path, body)
					if resp.Status != 404 || resp.code() != "not_found" {
						t.Errorf("%s: %s %s = %d %s, want 404 not_found", name, o.method, path, resp.Status, resp.Raw)
					}
					if d := string(resp.Env.Data); d != "" && d != "null" {
						t.Errorf("%s: %s %s returned data: %s", name, o.method, path, d)
					}
					for _, s := range secrets {
						if strings.Contains(resp.Raw, s) {
							t.Errorf("%s: %s %s leaks %q", name, o.method, path, s)
						}
					}
				}
			}

			r, override := e.setup(t)
			path, body := o.request(t, doc, r)
			if override != nil {
				body = override
			}
			before := 0
			if e.status == 403 {
				before = deniedRows(t, e.code)
			}
			resp := agent.do(o.method, path, body)
			if resp.Status != e.status || resp.code() != e.code {
				t.Fatalf("own project: %s %s = %d %q %s, want %d %q", o.method, path, resp.Status, resp.code(), resp.Raw, e.status, e.code)
			}
			if e.status == 403 {
				if after := deniedRows(t, e.code); after != before+1 {
					t.Errorf("own project: %s %s: %d new denied audit rows with %s for the agent token, want 1", o.method, path, after-before, e.code)
				}
			}
			for _, s := range secrets {
				if strings.Contains(resp.Raw, s) {
					t.Errorf("own project: %s %s leaks %q", o.method, path, s)
				}
			}
		})
	}
	for k := range expect {
		if !seen[k] {
			t.Errorf("expectation for %s, which is not in the OpenAPI document", k)
		}
	}
	if resourceRoutes < 20 {
		t.Fatalf("only %d resource routes covered", resourceRoutes)
	}

	// Paths that do not exist (admin-like or not): the scope check runs before
	// routing, so an agent token gets 403 scope_denied, audited, not 404.
	for _, req := range [][2]string{{"GET", "/teams"}, {"POST", "/admin/users"}, {"GET", "/nope"},
		{"GET", fmt.Sprintf("/changes/%d/nope", own.change)}, {"PATCH", "/me"}} {
		t.Run("unknown "+req[0]+" "+req[1], func(t *testing.T) {
			before := deniedRows(t, "scope_denied")
			resp := agent.do(req[0], req[1], nil)
			if resp.Status != 403 || resp.code() != "scope_denied" {
				t.Fatalf("%s %s = %d %s, want 403 scope_denied", req[0], req[1], resp.Status, resp.Raw)
			}
			if after := deniedRows(t, "scope_denied"); after != before+1 {
				t.Errorf("%s %s: %d new denied audit rows, want 1", req[0], req[1], after-before)
			}
		})
	}
}
