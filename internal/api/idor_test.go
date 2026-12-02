//go:build integration

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
)

// ids are one team's resources. Destructive routes act on their own
// resources (doomed*) so the positive control of a delete does not remove
// what later routes need.
type ids struct {
	project, change, token, connection int64
	doomedChange, doomedConnection     int64
	doomedProject                      int64
	doomedBudget                       string
}

// idorRoute is one route with a resource id. path and body are built from ids.
type idorRoute struct {
	method, template string
	path             func(ids) string
	body             func(ids) any
}

func idorRoutes() []idorRoute {
	p := func(f string) func(ids) string { return func(i ids) string { return fmt.Sprintf(f, i.project) } }
	c := func(f string) func(ids) string { return func(i ids) string { return fmt.Sprintf(f, i.change) } }
	none := func(ids) any { return nil }
	ver := func(ids) any { return map[string]any{"expected_version": 1} }
	decision := func(ids) any {
		return map[string]any{"proof_digest": "sha256:" + strings.Repeat("0", 64), "manifest_sha": "sha256:" + strings.Repeat("0", 64),
			"environment_id": 1, "expected_from_schema_sha": "sha256:" + strings.Repeat("0", 64), "expected_version": 1,
			"reason": strings.Repeat("reason ", 5)}
	}
	return []idorRoute{
		{"GET", "/projects/{id}", p("/projects/%d"), none},
		{"PATCH", "/projects/{id}", p("/projects/%d"), func(ids) any { return map[string]any{"expected_version": 1, "name": "renamed"} }},
		{"DELETE", "/projects/{id}", func(i ids) string { return fmt.Sprintf("/projects/%d", i.doomedProject) }, none},
		{"GET", "/projects/{id}/connections", p("/projects/%d/connections"), none},
		{"POST", "/projects/{id}/connections", p("/projects/%d/connections"), func(ids) any {
			return map[string]any{"env": fmt.Sprintf("e%d", time.Now().UnixNano()), "kind": "other", "dsn": "postgres://a:b@c/d"}
		}},
		{"GET", "/projects/{id}/budgets", p("/projects/%d/budgets"), none},
		{"PUT", "/projects/{id}/budgets/{invariant}", p("/projects/%d/budgets/" + budgetKey), func(ids) any { return map[string]any{"budget_ms": 250} }},
		{"GET", "/projects/{id}/changes", p("/projects/%d/changes"), none},
		{"POST", "/projects/{id}/changes", p("/projects/%d/changes"), func(ids) any { return map[string]any{"title": "x", "files": []any{vFile}} }},
		{"POST", "/projects/{id}/tokens", p("/projects/%d/tokens"), func(ids) any {
			return map[string]any{"scope": "human", "name": "x", "expires_in_hours": 1}
		}},
		{"GET", "/projects/{id}/audit", p("/projects/%d/audit"), none},
		{"GET", "/changes/{id}", c("/changes/%d"), none},
		{"GET", "/changes/{id}/files", c("/changes/%d/files"), none},
		{"GET", "/changes/{id}/source", c("/changes/%d/source"), none},
		{"PUT", "/changes/{id}/files", c("/changes/%d/files"), func(ids) any { return map[string]any{"expected_version": 1, "files": []any{vFile}} }},
		{"POST", "/changes/{id}/lint", c("/changes/%d/lint"), ver},
		{"POST", "/changes/{id}/rehearse", c("/changes/%d/rehearse"), ver},
		{"GET", "/changes/{id}/proof", c("/changes/%d/proof"), none},
		{"POST", "/changes/{id}/approve", c("/changes/%d/approve"), decision},
		{"POST", "/changes/{id}/approve-with-exception", c("/changes/%d/approve-with-exception"), decision},
		{"POST", "/changes/{id}/reject", c("/changes/%d/reject"), decision},
		{"DELETE", "/tokens/{id}", func(i ids) string { return fmt.Sprintf("/tokens/%d", i.token) }, none},
		{"PATCH", "/changes/{id}", c("/changes/%d"), func(ids) any { return map[string]any{"expected_version": 1, "title": "renamed"} }},
		{"DELETE", "/changes/{id}", func(i ids) string { return fmt.Sprintf("/changes/%d?expected_version=1", i.doomedChange) }, none},
		{"PATCH", "/connections/{id}", func(i ids) string { return fmt.Sprintf("/connections/%d", i.connection) },
			func(ids) any { return map[string]any{"system_identifier": fmt.Sprintf("%d", time.Now().UnixNano())} }},
		{"DELETE", "/connections/{id}", func(i ids) string { return fmt.Sprintf("/connections/%d", i.doomedConnection) }, none},
		{"DELETE", "/projects/{id}/budgets/{invariant}", func(i ids) string { return fmt.Sprintf("/projects/%d/budgets/%s", i.project, i.doomedBudget) }, none},
	}
}

func (w *world) teamIDs(t *testing.T, dev *client, project int64, owner store.User) ids {
	t.Helper()
	ch := dev.createChange(project)
	_, h, _ := auth.NewToken()
	tok, err := w.st.CreateToken(context.Background(), store.Actor{Kind: store.ActorAdminCLI, Name: "t"},
		store.TokenInput{OwnerID: owner.ID, ProjectID: project, Scope: store.ScopeHuman, Hash: h, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	doomed := dev.createChange(project)
	admin := store.Actor{Kind: store.ActorAdminCLI, Name: "t"}
	conn, err := w.st.CreateConnection(context.Background(), admin, store.ConnectionInput{ProjectID: project, Env: "idor-keep", Kind: store.KindOther, DSN: "postgres://a:b@c/d"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := w.st.CreateConnection(context.Background(), admin, store.ConnectionInput{ProjectID: project, Env: "idor-doomed", Kind: store.KindOther, DSN: "postgres://a:b@c/d"})
	if err != nil {
		t.Fatal(err)
	}
	const doomedBudget = "read_stall_budget.public.idor"
	if err := w.st.SetBudget(context.Background(), admin, project, doomedBudget, 100); err != nil {
		t.Fatal(err)
	}
	pr, err := w.st.GetProject(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	doomedProject, err := w.st.CreateProject(context.Background(), admin, pr.TeamID, fmt.Sprintf("doomed-%d", project))
	if err != nil {
		t.Fatal(err)
	}
	return ids{doomedProject: doomedProject.ID, project: project, change: ch.ID, token: tok.ID, connection: conn.ID,
		doomedChange: doomed.ID, doomedConnection: gone.ID, doomedBudget: doomedBudget}
}

// Z-AC1, Z-AC2: every route with a resource id answers 404 across teams, with
// the same body as a non-existent id; positive controls on both accounts.
func TestIDOR_CrossTeam(t *testing.T) {
	w := newWorld(t)
	devA, dbaA, devB, dbaB := w.login("dev@a.test"), w.login("dba@a.test"), w.login("dev@b.test"), w.login("dba@b.test")
	a := w.teamIDs(t, devA, w.pa.ID, w.devA)
	b := w.teamIDs(t, devB, w.pb.ID, w.devB)
	missing := ids{doomedProject: 9_999_999, project: 9_999_999, change: 9_999_999, token: 9_999_999, connection: 9_999_999,
		doomedChange: 9_999_999, doomedConnection: 9_999_999, doomedBudget: "read_stall_budget.public.idor"}

	for _, rt := range idorRoutes() {
		t.Run(rt.method+" "+rt.template, func(t *testing.T) {
			for _, cross := range []struct {
				name string
				c    *client
				own  ids
				foe  ids
			}{{"A on B", devA, a, b}, {"A dba on B", dbaA, a, b}, {"B on A", devB, b, a}, {"B dba on A", dbaB, b, a}} {
				foreign := cross.c.do(rt.method, rt.path(cross.foe), rt.body(cross.foe))
				absent := cross.c.do(rt.method, rt.path(missing), rt.body(missing))
				if foreign.Status != 404 || foreign.code() != "not_found" {
					t.Errorf("%s: foreign %d %s", cross.name, foreign.Status, foreign.Raw)
				}
				if absent.Status != 404 || foreign.Env.Error == nil || absent.Env.Error == nil || *foreign.Env.Error != *absent.Env.Error {
					t.Errorf("%s: foreign and missing differ: %s vs %s", cross.name, foreign.Raw, absent.Raw)
				}
			}
			// positive controls: each DBA reaches its own team's resource
			for _, ctl := range []struct {
				name string
				c    *client
				own  ids
			}{{"A dba on A", dbaA, a}, {"B dba on B", dbaB, b}} {
				r := ctl.c.do(rt.method, rt.path(ctl.own), rt.body(ctl.own))
				if r.Status == 401 || r.Status == 403 || r.Status == 404 {
					t.Errorf("positive control %s failed: %d %s", ctl.name, r.Status, r.Raw)
				}
			}
		})
	}
}

// Z-AC11: a new route with a resource id must be added to the IDOR table.
func TestIDOR_RouteCoverage(t *testing.T) {
	covered := map[string]bool{}
	for _, rt := range idorRoutes() {
		covered[rt.method+" "+rt.template] = true
	}
	srv := New(nil, Options{})
	for path, item := range srv.OpenAPI().Paths {
		if !strings.Contains(path, "{") {
			continue
		}
		for method, op := range map[string]*huma.Operation{"GET": item.Get, "POST": item.Post, "PUT": item.Put, "DELETE": item.Delete, "PATCH": item.Patch} {
			if op == nil {
				continue
			}
			if !covered[method+" "+path] {
				t.Errorf("route %s %s has no IDOR case", method, path)
			}
		}
	}
}
