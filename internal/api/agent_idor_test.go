//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// openAPIOp is one operation of the generated OpenAPI document.
type openAPIOp struct {
	method, path string
	op           map[string]any
}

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

func openAPIOps(doc map[string]any) []openAPIOp {
	var out []openAPIOp
	for path, item := range doc["paths"].(map[string]any) {
		for method, op := range item.(map[string]any) {
			switch method {
			case "get", "post", "put", "patch", "delete":
				out = append(out, openAPIOp{strings.ToUpper(method), path, op.(map[string]any)})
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
				v = budgetKey
			case name != "id":
				t.Fatalf("%s %s: no id source for path parameter {%s}", o.method, o.path, name)
			case strings.HasPrefix(o.path, "/projects/"):
				v = strconv.FormatInt(r.project, 10)
			case strings.HasPrefix(o.path, "/changes/"):
				v = strconv.FormatInt(r.change, 10)
			case strings.HasPrefix(o.path, "/connections/"):
				v = strconv.FormatInt(r.connection, 10)
			case strings.HasPrefix(o.path, "/tokens/"):
				v = strconv.FormatInt(r.token, 10)
			default:
				t.Fatalf("%s %s: no id source for {id}", o.method, o.path)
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

var decisionRoute = regexp.MustCompile(`/(approve|approve-with-exception|reject)$`)

// #39, Z-AC1/Z-AC3/Z-AC5: an agent token (agent:propose, project PA of team A)
// never reaches another project's resource, in its own team (PA2) or another
// team (PB): every resource route answers 404 not_found with no data. On its
// own project, approve and reject answer 403 agent_tokens_cannot_approve.
// The cases come from the OpenAPI document, so a new route is covered (or
// fails) without editing this test.
func TestAgentToken_EveryRouteFromOpenAPI(t *testing.T) {
	w := newWorld(t)
	devA, devB := w.login("dev@a.test"), w.login("dev@b.test")
	agent := w.token(w.agentA)
	own := w.teamIDs(t, devA, w.pa.ID, w.devA)
	foreign := map[string]ids{
		"same team, other project": w.teamIDs(t, devA, w.pa2.ID, w.devA),
		"other team":               w.teamIDs(t, devB, w.pb.ID, w.devB),
	}
	// Data that must never appear in an agent's response for another project.
	secrets := []string{w.pa2.Name, w.pb.Name, `"project_id":` + strconv.FormatInt(w.pa2.ID, 10), `"project_id":` + strconv.FormatInt(w.pb.ID, 10)}

	doc := openAPIDoc(t)
	ops := openAPIOps(doc)
	if len(ops) < 20 {
		t.Fatalf("only %d operations in the OpenAPI document", len(ops))
	}
	resourceRoutes := 0
	for _, o := range ops {
		if !strings.Contains(o.path, "{") {
			continue
		}
		resourceRoutes++
		t.Run(o.method+" "+o.path, func(t *testing.T) {
			for name, r := range foreign {
				path, body := o.request(t, doc, r)
				resp := agent.do(o.method, path, body)
				if resp.Status != 404 || resp.code() != "not_found" {
					t.Errorf("%s: %s %s = %d %s, want 404 not_found", name, o.method, path, resp.Status, resp.Raw)
				}
				if string(resp.Env.Data) != "" && string(resp.Env.Data) != "null" {
					t.Errorf("%s: %s %s returned data: %s", name, o.method, path, resp.Env.Data)
				}
				for _, s := range secrets {
					if strings.Contains(resp.Raw, s) {
						t.Errorf("%s: %s %s leaks %q: %s", name, o.method, path, s, resp.Raw)
					}
				}
			}
			if decisionRoute.MatchString(o.path) {
				path, body := o.request(t, doc, own)
				if resp := agent.do(o.method, path, body); resp.Status != 403 || resp.code() != "agent_tokens_cannot_approve" {
					t.Errorf("own project: %s %s = %d %s, want 403 agent_tokens_cannot_approve", o.method, path, resp.Status, resp.Raw)
				}
			}
		})
	}
	if resourceRoutes < 20 {
		t.Fatalf("only %d resource routes covered", resourceRoutes)
	}

	// Routes without a resource id: never another project's data, and only
	// reads of the token's own scope succeed.
	allowed := map[string]bool{"GET /me": true, "GET /projects": true}
	for _, o := range ops {
		if strings.Contains(o.path, "{") {
			continue
		}
		t.Run(o.method+" "+o.path, func(t *testing.T) {
			path, body := o.request(t, doc, own)
			resp := agent.do(o.method, path, body)
			ok := resp.Status >= 200 && resp.Status < 300
			if ok && !allowed[o.method+" "+o.path] {
				t.Errorf("%s %s = %d %s; an agent token must not succeed here", o.method, path, resp.Status, resp.Raw)
			}
			for _, s := range secrets {
				if strings.Contains(resp.Raw, s) {
					t.Errorf("%s %s leaks %q: %s", o.method, path, s, resp.Raw)
				}
			}
		})
	}
}
