//go:build integration

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"time"

	"fmt"
	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/auth"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// The submission gate: login → change → rehearse (red, then green) → developer
// cannot approve → DBA approves → edit makes it stale.
func TestPath_LoginChangeRehearseProofApprove(t *testing.T) {
	w := newWorld(t)
	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")

	if r := dev.do("GET", "/me", nil); r.Status != 200 || !r.Env.OK {
		t.Fatalf("me: %d %s", r.Status, r.Raw)
	}
	ch := dev.step("lint", dev.createChange(w.pa.ID))
	if ch.Status != "linted" {
		t.Fatalf("lint: %s", ch.Status)
	}
	w.engine.Queue(proof.VerdictRed, proof.VerdictGreen)
	ch = dev.step("rehearse", ch)
	if ch.Status != "rehearsed_red" {
		t.Fatalf("first rehearsal: %s", ch.Status)
	}
	red := dev.proof(ch)
	if red.Proof.Verdict != proof.VerdictRed {
		t.Fatalf("proof verdict %s", red.Proof.Verdict)
	}
	if r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, red, w.envA)); r.Status != 409 || r.code() != "proof_not_green" {
		t.Fatalf("approve red: %d %s", r.Status, r.Raw)
	}
	ch = dev.step("rehearse", ch)
	if ch.Status != "rehearsed_green" {
		t.Fatalf("second rehearsal: %s", ch.Status)
	}
	green := dev.proof(ch)

	if r := dev.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, green, w.envA)); r.Status != 403 || r.code() != "role_required_dba" {
		t.Fatalf("developer approve: %d %s", r.Status, r.Raw)
	}
	r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, green, w.envA), "Idempotency-Key", "k1")
	if r.Status != 200 {
		t.Fatalf("dba approve: %d %s", r.Status, r.Raw)
	}
	var dec struct {
		Status  string `json:"status"`
		Version int64  `json:"version"`
	}
	r.data(t, &dec)
	if dec.Status != "approved" {
		t.Fatalf("status %s", dec.Status)
	}
	if again := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, green, w.envA), "Idempotency-Key", "k1"); again.Status != 200 || string(again.Env.Data) != string(r.Env.Data) {
		t.Fatalf("idempotent replay: %d %s", again.Status, again.Raw)
	}
	var shown changeOut
	dev.do("GET", fmt.Sprintf("/changes/%d", ch.ID), nil).data(t, &shown)
	if shown.Status != "approved" {
		t.Fatalf("show: %s", shown.Status)
	}

	edited := map[string]any{"kind": "V", "name": "V2__idx.sql", "transactional": false, "sql": "CREATE INDEX CONCURRENTLY i2 ON public.customer_interactions (id);"}
	r = dev.do("PUT", fmt.Sprintf("/changes/%d/files", ch.ID), map[string]any{"expected_version": dec.Version, "files": []any{edited}})
	if r.Status != 200 {
		t.Fatalf("edit: %d %s", r.Status, r.Raw)
	}
	var after changeOut
	r.data(t, &after)
	if after.Status != "stale" {
		t.Fatalf("edit after approval: %s", after.Status)
	}
	aps, _ := w.st.Approvals(context.Background(), ch.ID)
	if len(aps) != 1 || aps[0].SupersededAt == nil {
		t.Fatalf("approval not superseded: %+v", aps)
	}
}

// R02 / P-AC3 over HTTP.
func TestApprove_AuthorCannotApprove(t *testing.T) {
	w := newWorld(t)
	dba := w.login("dba@a.test")
	ch, p := w.greenChange(dba, w.pa.ID)
	r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, w.envA))
	if r.Status != 403 || r.code() != "author_cannot_approve" {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
}

func TestUnauthenticated401(t *testing.T) {
	w := newWorld(t)
	anon := w.token("")
	for _, path := range []string{"/me", "/projects", fmt.Sprintf("/projects/%d", w.pa.ID)} {
		if r := anon.do("GET", path, nil); r.Status != 401 || r.code() != "unauthenticated" {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	if r := w.token("pgal_not-a-token").do("GET", "/me", nil); r.Status != 401 {
		t.Errorf("unknown token: %d", r.Status)
	}
	if r := anon.do("POST", "/sessions", map[string]string{"email": "dev@a.test", "password": "wrong"}); r.Status != 401 || r.code() != "unauthenticated" {
		t.Errorf("bad password: %d %s", r.Status, r.Raw)
	}
	// Z-AC10: a revoked token is refused.
	if err := w.st.RevokeToken(context.Background(), store.Actor{Kind: store.ActorAdminCLI, Name: "t"}, w.agentAID); err != nil {
		t.Fatal(err)
	}
	if r := w.token(w.agentA).do("GET", "/me", nil); r.Status != 401 {
		t.Errorf("revoked token: %d", r.Status)
	}
}

func TestCSRF_CookieSessionNeedsToken(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	csrf := dev.csrf
	dev.csrf = ""
	path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
	body := map[string]any{"title": "x", "files": []any{vFile}}
	if r := dev.do("POST", path, body); r.Status != 403 || r.code() != "csrf_failed" {
		t.Fatalf("no CSRF header: %d %s", r.Status, r.Raw)
	}
	if r := dev.do("POST", path, body, "X-CSRF-Token", "forged"); r.Status != 403 {
		t.Fatalf("forged CSRF header: %d", r.Status)
	}
	if r := dev.do("GET", "/me", nil); r.Status != 200 {
		t.Fatalf("safe method needs no CSRF: %d", r.Status)
	}
	dev.csrf = csrf
	if r := dev.do("POST", path, body); r.Status != 201 {
		t.Fatalf("with CSRF: %d %s", r.Status, r.Raw)
	}
	// bearer tokens are not cookie-borne: no CSRF needed
	if r := w.token(w.agentA).do("POST", path, body); r.Status != 201 {
		t.Fatalf("bearer without CSRF: %d %s", r.Status, r.Raw)
	}
	// logout ends the session
	if r := dev.do("DELETE", "/sessions/current", nil); r.Status != 200 {
		t.Fatalf("logout: %d %s", r.Status, r.Raw)
	}
	if r := dev.do("GET", "/me", nil); r.Status != 401 {
		t.Fatalf("after logout: %d", r.Status)
	}
}

// Z-AC8: no team, user or role management over HTTP.
func TestNoHTTPAdminRoutes(t *testing.T) {
	w := newWorld(t)
	dba, agent := w.login("dba@a.test"), w.token(w.agentA)
	for _, path := range []string{"/teams", "/users", "/roles", "/memberships", "/admin/teams",
		fmt.Sprintf("/teams/%d/members", w.teamA.ID), fmt.Sprintf("/users/%d/roles", w.dbaA.ID)} {
		for _, m := range []string{"GET", "POST", "PUT", "DELETE"} {
			if r := dba.do(m, path, map[string]any{}); r.Status != 404 || r.code() != "not_found" {
				t.Errorf("human %s %s: %d %s", m, path, r.Status, r.Raw)
			}
			if r := agent.do(m, path, map[string]any{}); r.Status != 403 || r.code() != "scope_denied" {
				t.Errorf("agent %s %s: %d %s", m, path, r.Status, r.Raw)
			}
		}
	}
}

// Z-AC7
func TestDeveloper_DBAActions403(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	for name, req := range map[string][3]any{
		"set budget":        {"PUT", fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, budgetKey), map[string]any{"budget_ms": 500}},
		"create connection": {"POST", fmt.Sprintf("/projects/%d/connections", w.pa.ID), map[string]any{"env": "x", "kind": "other", "dsn": "postgres://a:b@c/d"}},
		"read audit":        {"GET", fmt.Sprintf("/projects/%d/audit", w.pa.ID), nil},
		"delete budget":     {"DELETE", fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, budgetKey), nil},
		"update connection": {"PATCH", fmt.Sprintf("/connections/%d", w.envA.ID), map[string]any{"env": "x"}},
		"delete connection": {"DELETE", fmt.Sprintf("/connections/%d", w.envA.ID), nil},
	} {
		if r := dev.do(req[0].(string), req[1].(string), req[2]); r.Status != 403 || r.code() != "role_required_dba" {
			t.Errorf("%s: %d %s", name, r.Status, r.Raw)
		}
	}
}

// Z-AC3, Z-AC6: agent token in its own project.
func TestAgentToken_Denied(t *testing.T) {
	w := newWorld(t)
	dev, agent := w.login("dev@a.test"), w.token(w.agentA)
	ch, p := w.greenChange(dev, w.pa.ID)
	cases := []struct {
		name, method, path string
		body               any
		code               string
	}{
		{"approve", "POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, w.envA), "agent_tokens_cannot_approve"},
		{"approve with exception", "POST", fmt.Sprintf("/changes/%d/approve-with-exception", ch.ID),
			func() map[string]any {
				b := approveBody(ch, p, w.envA)
				b["reason"] = strings.Repeat("r", 30)
				return b
			}(), "agent_tokens_cannot_approve"},
		{"reject", "POST", fmt.Sprintf("/changes/%d/reject", ch.ID), map[string]any{"expected_version": ch.Version, "reason": "no"}, "agent_tokens_cannot_approve"},
		{"create token", "POST", fmt.Sprintf("/projects/%d/tokens", w.pa.ID), map[string]any{"scope": "human", "name": "x", "expires_in_hours": 1}, "scope_denied"},
		{"set budget", "PUT", fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, budgetKey), map[string]any{"budget_ms": 1}, "scope_denied"},
		{"create connection", "POST", fmt.Sprintf("/projects/%d/connections", w.pa.ID), map[string]any{"env": "x", "kind": "other", "dsn": "postgres://a:b@c/d"}, "scope_denied"},
		{"list connections", "GET", fmt.Sprintf("/projects/%d/connections", w.pa.ID), nil, "scope_denied"},
		{"read audit", "GET", fmt.Sprintf("/projects/%d/audit", w.pa.ID), nil, "scope_denied"},
		{"revoke token", "DELETE", fmt.Sprintf("/tokens/%d", w.agentAID), nil, "scope_denied"},
		{"delete budget", "DELETE", fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, budgetKey), nil, "scope_denied"},
		{"update connection", "PATCH", fmt.Sprintf("/connections/%d", w.envA.ID), map[string]any{"env": "x"}, "scope_denied"},
		{"delete connection", "DELETE", fmt.Sprintf("/connections/%d", w.envA.ID), nil, "scope_denied"},
		{"delete change", "DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", ch.ID, ch.Version), nil, "scope_denied"},
		{"roles", "POST", "/roles", map[string]any{}, "scope_denied"},
	}
	for _, c := range cases {
		if r := agent.do(c.method, c.path, c.body); r.Status != 403 || r.code() != c.code {
			t.Errorf("%s: %d %s", c.name, r.Status, r.Raw)
		}
	}
	if got := w.status(ch.ID); got != "rehearsed_green" {
		t.Fatalf("agent changed status: %s", got)
	}
	es, _ := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: w.pa.ID})
	denied := 0
	for _, e := range es {
		if e.Result == "denied" && e.ActorKind == "token" {
			denied++
		}
	}
	if denied < 9 {
		t.Fatalf("denied agent attempts audited: %d", denied)
	}
}

func (w *world) status(id int64) string {
	c, err := w.st.GetChange(context.Background(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(c.Status)
}

// Z-AC4
func TestAgentToken_Allowed(t *testing.T) {
	w := newWorld(t)
	agent := w.token(w.agentA)
	w.engine.Queue(proof.VerdictGreen)
	ch := agent.step("rehearse", agent.step("lint", agent.createChange(w.pa.ID)))
	if ch.Status != "rehearsed_green" {
		t.Fatalf("status %s", ch.Status)
	}
	agent.proof(ch)
	for _, path := range []string{fmt.Sprintf("/projects/%d", w.pa.ID), fmt.Sprintf("/projects/%d/changes", w.pa.ID),
		fmt.Sprintf("/changes/%d", ch.ID), fmt.Sprintf("/changes/%d/files", ch.ID), fmt.Sprintf("/projects/%d/budgets", w.pa.ID), "/projects", "/me"} {
		if r := agent.do("GET", path, nil); r.Status != 200 {
			t.Errorf("%s: %d %s", path, r.Status, r.Raw)
		}
	}
	var list []struct {
		ID int64 `json:"id"`
	}
	agent.do("GET", "/projects", nil).data(t, &list)
	if len(list) != 1 || list[0].ID != w.pa.ID {
		t.Fatalf("agent sees projects %v, want only its own", list)
	}
	// Z-AC6: the change was authored by the token; its owner (DBA A) cannot approve it either.
	dba := w.login("dba@a.test")
	p := dba.proof(ch)
	if r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, w.envA)); r.Status != 403 || r.code() != "author_cannot_approve" {
		t.Fatalf("owner approves own agent's change: %d %s", r.Status, r.Raw)
	}
}

// Z-AC5 and foreign team.
func TestAgentToken_OtherProject404(t *testing.T) {
	w := newWorld(t)
	agent, devA, devB := w.token(w.agentA), w.login("dev@a.test"), w.login("dev@b.test")
	inPA2 := devA.createChange(w.pa2.ID)
	inPB := devB.createChange(w.pb.ID)
	for _, path := range []string{fmt.Sprintf("/projects/%d", w.pa2.ID), fmt.Sprintf("/projects/%d/changes", w.pa2.ID),
		fmt.Sprintf("/changes/%d", inPA2.ID), fmt.Sprintf("/projects/%d", w.pb.ID), fmt.Sprintf("/changes/%d", inPB.ID)} {
		if r := agent.do("GET", path, nil); r.Status != 404 || r.code() != "not_found" {
			t.Errorf("read %s: %d %s", path, r.Status, r.Raw)
		}
	}
	for _, p := range []int64{w.pa2.ID, w.pb.ID} {
		if r := agent.do("POST", fmt.Sprintf("/projects/%d/changes", p), map[string]any{"title": "x", "files": []any{vFile}}); r.Status != 404 {
			t.Errorf("propose in %d: %d %s", p, r.Status, r.Raw)
		}
	}
}

// The rehearse request declares the authoring agent's model family; it reaches the engine
// (the adversary must differ from it). Invalid values are refused.
func TestRehearse_AuthorFamilyHeader(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	ch := dev.step("lint", dev.createChange(w.pa.ID))
	w.engine.Queue(proof.VerdictGreen)
	r := dev.do("POST", fmt.Sprintf("/changes/%d/rehearse", ch.ID), map[string]any{"expected_version": ch.Version}, "X-Pgairlock-Author-Family", "anthropic")
	if r.Status != 200 || w.engine.LastAuthorFamily() != "anthropic" {
		t.Fatalf("rehearse: %d %s; engine saw %q", r.Status, r.Raw, w.engine.LastAuthorFamily())
	}
	var after changeOut
	r.data(t, &after)
	bad := dev.do("POST", fmt.Sprintf("/changes/%d/rehearse", ch.ID), map[string]any{"expected_version": after.Version}, "X-Pgairlock-Author-Family", "Anthropic Claude")
	if bad.Status != 422 || bad.code() != "invalid_input" {
		t.Fatalf("invalid family: %d %s", bad.Status, bad.Raw)
	}
}

func TestLogin_FailedAttemptsAudited(t *testing.T) {
	w := newWorld(t)
	for i, email := range []string{"dev@a.test", "unknown@a.test"} {
		r := w.token("").do("POST", "/sessions", map[string]string{"email": email, "password": "wrong-password-sentinel"})
		if r.Status != 401 || r.code() != "unauthenticated" {
			t.Fatalf("failed login: %d %s", r.Status, r.Raw)
		}
		entries, err := w.st.Audit(context.Background(), store.AuditFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var attempts []store.AuditEntry
		for _, e := range entries {
			if e.Action == "session.login" {
				attempts = append(attempts, e)
			}
		}
		if len(attempts) != i+1 {
			t.Fatalf("login audit rows = %d, want %d", len(attempts), i+1)
		}
		for _, e := range attempts {
			if e.ID == 0 || e.At.IsZero() || e.RequestID == "" {
				t.Fatalf("missing audit metadata: %+v", e)
			}
			// Every stored payload field is pinned, excluding generated correlation metadata.
			// Neither credentials nor account existence may appear anywhere in the row.
			e.ID, e.At, e.RequestID = 0, time.Time{}, ""
			want := store.AuditEntry{ActorKind: "system", ActorName: "anonymous",
				Action: "session.login", ResourceKind: "session", Result: "denied", ErrorCode: "unauthenticated"}
			if !reflect.DeepEqual(e, want) {
				t.Fatalf("unexpected login audit payload: %+v", e)
			}
		}
	}
}

func TestLogin_AdminCLIUserSecureCookie(t *testing.T) {
	w := newWorld(t)
	w.admin(password+"\n", "user", "create", "browser@a.test", "--password-stdin")
	srv := httptest.NewTLSServer(New(app.New(w.st, w.engine), Options{InsecureCookies: false}).Handler())
	defer srv.Close()
	resp, err := srv.Client().Post(srv.URL+"/sessions", "application/json",
		strings.NewReader(fmt.Sprintf(`{"email":"browser@a.test","password":%q}`, password)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status: %d", resp.StatusCode)
	}
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == auth.SessionCookieName {
			if session != nil {
				t.Fatal("duplicate session cookie")
			}
			session = c
		}
	}
	if session == nil {
		t.Fatalf("missing session Set-Cookie: %v", resp.Header.Values("Set-Cookie"))
	}
	if session.Value == "" || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie attributes: %s", session)
	}
}

// #5: a console session ends after SessionIdle without requests (idle expiry)
// and after SessionLifetime even when it is used throughout (absolute expiry);
// both answer 401 unauthenticated.
func TestSession_IdleAndAbsoluteExpiry401(t *testing.T) {
	w := newWorld(t)
	idle := app.New(w.st, w.engine).SessionIdle
	if idle <= 0 || idle >= auth.SessionLifetime {
		t.Fatalf("default SessionIdle %v, want 0 < idle < %v", idle, auth.SessionLifetime)
	}
	me := func(c *client) reply { return c.do("GET", "/me", nil) }

	// Idle: a request inside the window keeps the session alive; silence beyond it ends it.
	dev := w.login("dev@a.test")
	w.clock.Advance(idle - time.Minute)
	if r := me(dev); r.Status != 200 {
		t.Fatalf("within idle window: %d %s", r.Status, r.Raw)
	}
	w.clock.Advance(idle - time.Minute)
	if r := me(dev); r.Status != 200 {
		t.Fatalf("request moved the idle window: %d %s", r.Status, r.Raw)
	}
	w.clock.Advance(idle + time.Minute)
	if r := me(dev); r.Status != 401 || r.code() != "unauthenticated" {
		t.Fatalf("idle session: %d %s", r.Status, r.Raw)
	}

	// Absolute: used every idle/2, the session still ends at SessionLifetime.
	dba := w.login("dba@a.test")
	start := w.clock.Now()
	for w.clock.Now().Sub(start) < auth.SessionLifetime-idle/2 {
		w.clock.Advance(idle / 2)
		if r := me(dba); r.Status != 200 {
			t.Fatalf("active session at +%v: %d %s", w.clock.Now().Sub(start), r.Status, r.Raw)
		}
	}
	w.clock.Advance(idle / 2)
	if r := me(dba); r.Status != 401 || r.code() != "unauthenticated" {
		t.Fatalf("session past its lifetime: %d %s", r.Status, r.Raw)
	}
}
