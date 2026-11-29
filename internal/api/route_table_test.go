package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
)

// nonAPIRoutes are the routes the router serves outside the OpenAPI document:
// the console (webRoutes), the OpenAPI documents themselves and the MCP
// endpoint (agent:propose tokens only, tested in mcp_test.go). Any other
// route the router serves must be in the OpenAPI document.
var nonAPIRoutes = map[string]bool{
	"GET /": true, "GET /console": true, "GET /console/*": true, "GET /assets/*": true,
	"GET /theme.js": true, "GET /favicon.svg": true,
	"GET /openapi.json": true, "GET /openapi.yaml": true, "GET /openapi-3.0.json": true, "GET /openapi-3.0.yaml": true,
	"POST " + MCPPath: true,
}

// registeredRoutes walks the server's router: every method and pattern it
// actually serves, whether registered through huma or directly on chi.
func registeredRoutes(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := chi.Walk(s.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		out[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// documentedRoutes are the operations of the server's OpenAPI document.
func documentedRoutes(s *Server) map[string]bool {
	out := map[string]bool{}
	for path, item := range s.OpenAPI().Paths {
		for method, op := range map[string]*huma.Operation{"GET": item.Get, "POST": item.Post, "PUT": item.Put, "DELETE": item.Delete,
			"PATCH": item.Patch, "HEAD": item.Head, "OPTIONS": item.Options, "TRACE": item.Trace} {
			if op != nil {
				out[method+" "+path] = true
			}
		}
	}
	return out
}

func isResourceRoute(key string) bool { return strings.Contains(key, "{") }

// routeGaps compares what the router serves with the OpenAPI document and,
// when expected is not nil, with a test's expectations for resource routes:
//   - a served route that is neither documented nor a known non-API route;
//   - a documented operation the router does not serve;
//   - a served resource route without an expectation;
//   - an expectation for a route the router does not serve as a resource route.
func routeGaps(registered, documented, expected map[string]bool) []string {
	var gaps []string
	for k := range registered {
		if !documented[k] && !nonAPIRoutes[k] {
			gaps = append(gaps, fmt.Sprintf("%s: served by the router but not in the OpenAPI document", k))
		}
		if expected != nil && isResourceRoute(k) && !expected[k] {
			gaps = append(gaps, fmt.Sprintf("%s: resource route served by the router has no expectation", k))
		}
	}
	for k := range documented {
		if !registered[k] {
			gaps = append(gaps, fmt.Sprintf("%s: in the OpenAPI document but not served by the router", k))
		}
	}
	for k := range expected {
		if !registered[k] || !isResourceRoute(k) {
			gaps = append(gaps, fmt.Sprintf("%s: expectation for a route the router does not serve as a resource route", k))
		}
	}
	sort.Strings(gaps)
	return gaps
}

// The router serves exactly the OpenAPI document plus the console and the
// documents themselves, so OpenAPI-driven route tests see every route.
func TestRouteTable_RouterMatchesOpenAPI(t *testing.T) {
	s := New(nil, Options{Web: consoleFS})
	for _, g := range routeGaps(registeredRoutes(t, s), documentedRoutes(s), nil) {
		t.Error(g)
	}
}

// The check itself: a resource route registered on the router behind huma's
// back, and an expectation for a route that is not served, are both reported.
func TestRouteTable_DetectsUndocumentedRoute(t *testing.T) {
	s := New(nil, Options{Web: consoleFS})
	expected := map[string]bool{"GET /changes/{id}/ghost": true}
	for k := range documentedRoutes(s) {
		if isResourceRoute(k) {
			expected[k] = true
		}
	}
	s.router.Get("/changes/{id}/backdoor", func(http.ResponseWriter, *http.Request) {})
	got := strings.Join(routeGaps(registeredRoutes(t, s), documentedRoutes(s), expected), "\n")
	for _, want := range []string{
		"GET /changes/{id}/backdoor: served by the router but not in the OpenAPI document",
		"GET /changes/{id}/backdoor: resource route served by the router has no expectation",
		"GET /changes/{id}/ghost: expectation for a route the router does not serve as a resource route",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("gap not reported: %q\ngot:\n%s", want, got)
		}
	}
}
