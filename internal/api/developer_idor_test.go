//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// devExpect is what a developer session gets on a resource of its own team:
// a 2xx (the positive control) or a 403 with its code from the scope matrix.
// setup returns the ids to call with (fresh fixtures for mutations) and,
// optionally, a body that replaces the sampled one.
type devExpect struct {
	status int
	code   string
	setup  func(t *testing.T, s devSide) (ids, any)
}

// devSide is one developer with its team's project and resources.
type devSide struct {
	name    string
	c       *client
	user    store.User
	project int64
	own     ids
}

// #7, Z-AC1/Z-AC2/Z-AC11 for developers: every operation of the OpenAPI
// document with a resource id, called by developer A1 (team A) and developer
// B1 (team B):
//   - with the other team's ids: 404 not_found with the same error as a
//     non-existent id, no data, none of the other project's identifiers;
//   - on its own team's resources: the scope matrix's developer column, a 2xx
//     for every action a developer may take (so a handler that always answers
//     404 fails) and 403 role_required_dba for the DBA-only ones.
//
// A resource route the router serves (walked from chi, not only read from the
// OpenAPI document) without an entry below, a route served outside the
// document, or an entry for a route that is not served, fails the test, so
// new routes cannot go untested.
func TestDeveloper_EveryRouteFromOpenAPI(t *testing.T) {
	w := newWorld(t)
	devA, devB := w.login("dev@a.test"), w.login("dev@b.test")
	a := devSide{"developer A1", devA, w.devA, w.pa.ID, w.teamIDs(t, devA, w.pa.ID, w.devA)}
	b := devSide{"developer B1", devB, w.devB, w.pb.ID, w.teamIDs(t, devB, w.pb.ID, w.devB)}
	missing := ids{project: 9_999_999, change: 9_999_999, token: 9_999_999, connection: 9_999_999,
		doomedChange: 9_999_999, doomedConnection: 9_999_999, doomedBudget: "read_stall_budget.public.idor"}

	// Fixture steps fail the subtest that needs them.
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
	// draft: a fresh draft the developer authored, version 1.
	draft := func(t *testing.T, s devSide) changeOut {
		return call(t, s.c, 201, "POST", fmt.Sprintf("/projects/%d/changes", s.project), map[string]any{"title": "fixture", "files": []any{vFile}})
	}
	step := func(t *testing.T, s devSide, action string, ch changeOut) changeOut {
		return call(t, s.c, 200, "POST", fmt.Sprintf("/changes/%d/%s", ch.ID, action), map[string]any{"expected_version": ch.Version})
	}

	ownIDs := func(_ *testing.T, s devSide) (ids, any) { return s.own, nil }
	fresh := func(t *testing.T, s devSide) (ids, any) {
		r := s.own
		r.change = draft(t, s).ID
		r.doomedChange = r.change
		return r, nil
	}
	rehearsed := func(t *testing.T, s devSide) (ids, any) {
		r := s.own
		w.engine.Queue(proof.VerdictGreen)
		r.change = step(t, s, "rehearse", step(t, s, "lint", draft(t, s))).ID
		return r, nil
	}
	ownToken := func(t *testing.T, s devSide) (ids, any) {
		_, h, _ := auth.NewToken()
		tok, err := w.st.CreateToken(context.Background(), store.Actor{Kind: store.ActorAdminCLI, Name: "t"},
			store.TokenInput{OwnerID: s.user.ID, ProjectID: s.project, Scope: store.ScopeHuman, Name: "own", Hash: h, ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatalf("fixture: token: %v", err)
		}
		r := s.own
		r.token = tok.ID
		return r, nil
	}
	allowed := func(status int, f func(*testing.T, devSide) (ids, any)) devExpect { return devExpect{status, "", f} }
	dbaOnly := devExpect{403, "role_required_dba", rehearsed}
	expect := map[string]devExpect{
		"PATCH /projects/{id}": allowed(200, ownIDs),
		"DELETE /projects/{id}": allowed(200, func(_ *testing.T, s devSide) (ids, any) {
			r := s.own
			r.project = r.doomedProject
			return r, nil
		}),
		"GET /projects/{id}":                        allowed(200, ownIDs),
		"GET /projects/{id}/connections":            allowed(200, ownIDs),
		"POST /projects/{id}/connections":           dbaOnly,
		"GET /projects/{id}/budgets":                allowed(200, ownIDs),
		"PUT /projects/{id}/budgets/{invariant}":    dbaOnly,
		"DELETE /projects/{id}/budgets/{invariant}": dbaOnly,
		"GET /projects/{id}/changes":                allowed(200, ownIDs),
		// The schema allows files or a source, so the minimal schema body has neither: send a V file.
		"POST /projects/{id}/changes": allowed(201, func(_ *testing.T, s devSide) (ids, any) {
			return s.own, map[string]any{"title": "x", "files": []any{vFile}}
		}),
		"POST /projects/{id}/tokens": allowed(201, ownIDs),
		"GET /projects/{id}/audit":   dbaOnly,
		"GET /changes/{id}":          allowed(200, ownIDs),
		"GET /changes/{id}/files":    allowed(200, ownIDs),
		"GET /changes/{id}/source":   allowed(200, ownIDs),
		"GET /changes/{id}/proof":    allowed(200, rehearsed),
		"PATCH /changes/{id}":        allowed(200, fresh),
		"PUT /changes/{id}/files": allowed(200, func(t *testing.T, s devSide) (ids, any) {
			r, _ := fresh(t, s)
			return r, map[string]any{"expected_version": 1, "files": []any{vFile}}
		}),
		"POST /changes/{id}/lint": allowed(200, fresh),
		"POST /changes/{id}/rehearse": allowed(200, func(t *testing.T, s devSide) (ids, any) {
			r, _ := fresh(t, s)
			linted := step(t, s, "lint", changeOut{ID: r.change, Version: 1})
			w.engine.Queue(proof.VerdictGreen)
			return r, map[string]any{"expected_version": linted.Version}
		}),
		"DELETE /changes/{id}":                      allowed(200, fresh),
		"POST /changes/{id}/approve":                dbaOnly,
		"POST /changes/{id}/approve-with-exception": dbaOnly,
		"POST /changes/{id}/reject":                 dbaOnly,
		"PATCH /connections/{id}":                   dbaOnly,
		"DELETE /connections/{id}":                  dbaOnly,
		"DELETE /tokens/{id}":                       allowed(200, ownToken),
	}

	// The routes come from the OpenAPI document below; first prove that the
	// router serves nothing else (a route registered on chi directly, outside
	// huma, would otherwise get no developer case) and that every resource
	// route the router serves has an expectation, and vice versa.
	routeSrv := New(nil, Options{Web: consoleFS}) // the route set newWorld serves
	expected := map[string]bool{}
	for k := range expect {
		expected[k] = true
	}
	for _, g := range routeGaps(registeredRoutes(t, routeSrv), documentedRoutes(routeSrv), expected) {
		t.Error(g)
	}

	doc := openAPIDoc(t)
	seen := map[string]bool{}
	resourceRoutes := 0
	for _, o := range openAPIOps(t, doc) {
		if !strings.Contains(o.path, "{") {
			continue // no resource id: nothing to scope by team (TestNoHTTPAdminRoutes, crud tests)
		}
		resourceRoutes++
		seen[o.key()] = true
		e, ok := expect[o.key()]
		if !ok {
			t.Errorf("%s: no expectation for a developer; add one", o.key())
			continue
		}
		t.Run(o.key(), func(t *testing.T) {
			for _, pair := range [][2]devSide{{a, b}, {b, a}} {
				me, foe := pair[0], pair[1]
				leaks := []string{`"project_id":` + strconv.FormatInt(foe.project, 10), `"id":` + strconv.FormatInt(foe.project, 10) + `,`}

				fPath, fBody := o.request(t, doc, foe.own)
				foreign := me.c.do(o.method, fPath, fBody)
				mPath, mBody := o.request(t, doc, missing)
				absent := me.c.do(o.method, mPath, mBody)
				if foreign.Status != 404 || foreign.code() != "not_found" {
					t.Errorf("%s on the other team: %s %s = %d %s, want 404 not_found", me.name, o.method, fPath, foreign.Status, foreign.Raw)
				}
				if absent.Status != foreign.Status || foreign.Env.Error == nil || absent.Env.Error == nil || *foreign.Env.Error != *absent.Env.Error {
					t.Errorf("%s: other team's id and a missing id differ: %d %s vs %d %s", me.name, foreign.Status, foreign.Raw, absent.Status, absent.Raw)
				}
				if d := string(foreign.Env.Data); d != "" && d != "null" {
					t.Errorf("%s on the other team: %s %s returned data: %s", me.name, o.method, fPath, d)
				}
				for _, s := range leaks {
					if strings.Contains(foreign.Raw, s) {
						t.Errorf("%s on the other team: %s %s leaks %q", me.name, o.method, fPath, s)
					}
				}

				r, override := e.setup(t, me)
				path, body := o.request(t, doc, r)
				if override != nil {
					body = override
				}
				resp := me.c.do(o.method, path, body)
				if resp.Status != e.status || resp.code() != e.code {
					t.Errorf("positive control %s on its own team: %s %s = %d %q %s, want %d %q",
						me.name, o.method, path, resp.Status, resp.code(), resp.Raw, e.status, e.code)
				}
			}
		})
	}
	for k := range expect {
		if !seen[k] {
			t.Errorf("expectation for %s, which is not a resource route of the OpenAPI document", k)
		}
	}
	if resourceRoutes < 20 {
		t.Fatalf("only %d resource routes covered", resourceRoutes)
	}
}
