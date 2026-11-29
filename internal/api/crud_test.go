//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// audited reports whether the project's audit log holds an allowed entry for action (and change, if set).
func (w *world) audited(t *testing.T, project int64, action string, change int64) bool {
	t.Helper()
	es, err := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.Action == action && e.Result == "allowed" && (change == 0 || (e.ChangeID != nil && *e.ChangeID == change)) {
			return true
		}
	}
	return false
}

func (w *world) noSecretInAudit(t *testing.T, project int64, secret string) {
	t.Helper()
	es, _ := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: project})
	for _, e := range es {
		if strings.Contains(fmt.Sprintf("%+v", e), secret) {
			t.Fatalf("audit entry holds the secret: %+v", e)
		}
	}
}

type changeMeta struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Intent  string `json:"intent"`
	Status  string `json:"status"`
	Version int64  `json:"version"`
}

func TestChange_CreateWithIntent(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	r := dev.do("POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"title": "t", "intent": "speed up the customer lookup", "files": []any{vFile}})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Raw)
	}
	var c changeMeta
	r.data(t, &c)
	if c.Intent != "speed up the customer lookup" {
		t.Fatalf("intent %q", c.Intent)
	}
	var shown changeMeta
	dev.do("GET", fmt.Sprintf("/changes/%d", c.ID), nil).data(t, &shown)
	if shown.Intent != c.Intent {
		t.Fatalf("read intent %q", shown.Intent)
	}
	long := dev.do("POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"title": "t", "intent": strings.Repeat("x", 2001), "files": []any{vFile}})
	if long.Status != 422 {
		t.Fatalf("intent over 2000 characters: %d %s", long.Status, long.Raw)
	}
}

func TestChange_UpdateTitleAndIntent(t *testing.T) {
	w := newWorld(t)
	dev, dev2, dba := w.login("dev@a.test"), w.login("dev2@a.test"), w.login("dba@a.test")
	ch := dev.createChange(w.pa.ID)
	path := fmt.Sprintf("/changes/%d", ch.ID)

	r := dev.do("PATCH", path, map[string]any{"expected_version": ch.Version, "title": "renamed", "intent": "why"})
	if r.Status != 200 {
		t.Fatalf("author update: %d %s", r.Status, r.Raw)
	}
	var c changeMeta
	r.data(t, &c)
	if c.Title != "renamed" || c.Intent != "why" || c.Status != "draft" || c.Version != ch.Version+1 {
		t.Fatalf("after update: %+v", c)
	}
	if !w.audited(t, w.pa.ID, "change.update", ch.ID) {
		t.Fatal("no change.update audit row")
	}
	if r := dev2.do("PATCH", path, map[string]any{"expected_version": c.Version, "title": "x"}); r.Status != 403 || r.code() != "author_or_dba_required" {
		t.Fatalf("other developer: %d %s", r.Status, r.Raw)
	}
	if r := dba.do("PATCH", path, map[string]any{"expected_version": c.Version - 1, "title": "x"}); r.Status != 409 || r.code() != "proof_changed" {
		t.Fatalf("old version: %d %s", r.Status, r.Raw)
	}
	if r := dba.do("PATCH", path, map[string]any{"expected_version": c.Version, "title": "by the dba"}); r.Status != 200 {
		t.Fatalf("dba update: %d %s", r.Status, r.Raw)
	}
	linted := dev.step("lint", changeOut{ID: ch.ID, Version: c.Version + 1})
	if r := dev.do("PATCH", path, map[string]any{"expected_version": linted.Version, "title": "linted is still a draft"}); r.Status != 200 {
		t.Fatalf("linted update: %d %s", r.Status, r.Raw)
	} else {
		var after changeMeta
		r.data(t, &after)
		if after.Status != "linted" {
			t.Fatalf("a title edit must not change the status: %s", after.Status)
		}
	}
	green, _ := w.greenChange(dev, w.pa.ID)
	if r := dev.do("PATCH", fmt.Sprintf("/changes/%d", green.ID), map[string]any{"expected_version": green.Version, "title": "x"}); r.Status != 409 || r.code() != "invalid_transition" {
		t.Fatalf("rehearsed change: %d %s", r.Status, r.Raw)
	}
}

func TestChange_DeleteDraft(t *testing.T) {
	w := newWorld(t)
	dev, dev2, dba, agent := w.login("dev@a.test"), w.login("dev2@a.test"), w.login("dba@a.test"), w.token(w.agentA)
	del := func(c *client, ch changeOut) reply {
		return c.do("DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", ch.ID, ch.Version), nil)
	}

	mine := dev.createChange(w.pa.ID)
	if r := dev2.do("DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", mine.ID, mine.Version), nil); r.Status != 403 || r.code() != "author_or_dba_required" {
		t.Fatalf("other developer: %d %s", r.Status, r.Raw)
	}
	if r := agent.do("DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", mine.ID, mine.Version), nil); r.Status != 403 || r.code() != "scope_denied" {
		t.Fatalf("agent token: %d %s", r.Status, r.Raw)
	}
	if r := dev.do("DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", mine.ID, mine.Version+5), nil); r.Status != 409 || r.code() != "proof_changed" {
		t.Fatalf("wrong version: %d %s", r.Status, r.Raw)
	}
	if r := del(dev, mine); r.Status != 200 {
		t.Fatalf("author delete: %d %s", r.Status, r.Raw)
	}
	if r := dev.do("GET", fmt.Sprintf("/changes/%d", mine.ID), nil); r.Status != 404 {
		t.Fatalf("deleted change still readable: %d", r.Status)
	}
	var list []changeMeta
	dev.do("GET", fmt.Sprintf("/projects/%d/changes", w.pa.ID), nil).data(t, &list)
	for _, c := range list {
		if c.ID == mine.ID {
			t.Fatal("deleted change still listed")
		}
	}
	if r := del(dev, mine); r.Status != 404 {
		t.Fatalf("second delete: %d %s", r.Status, r.Raw)
	}
	if !w.audited(t, w.pa.ID, "change.delete", mine.ID) {
		t.Fatal("no change.delete audit row")
	}

	linted := dev.step("lint", dev.createChange(w.pa.ID))
	if r := del(dba, linted); r.Status != 200 {
		t.Fatalf("dba deletes a linted draft: %d %s", r.Status, r.Raw)
	}
	green, _ := w.greenChange(dev, w.pa.ID)
	if r := del(dba, green); r.Status != 409 || r.code() != "invalid_transition" {
		t.Fatalf("rehearsed change: %d %s", r.Status, r.Raw)
	}
}

type connOut struct {
	ID               int64  `json:"id"`
	Env              string `json:"env"`
	DSN              string `json:"dsn"`
	SystemIdentifier string `json:"system_identifier"`
}

func TestConnection_UpdateAndDelete(t *testing.T) {
	w := newWorld(t)
	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")
	r := dba.do("POST", fmt.Sprintf("/projects/%d/connections", w.pa.ID), map[string]any{"env": "prod", "kind": "other", "dsn": "postgres://app:old-secret@db/app"})
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	var c connOut
	r.data(t, &c)
	path := fmt.Sprintf("/connections/%d", c.ID)

	if r := dev.do("PATCH", path, map[string]any{"env": "x"}); r.Status != 403 || r.code() != "role_required_dba" {
		t.Fatalf("developer update: %d %s", r.Status, r.Raw)
	}
	r = dba.do("PATCH", path, map[string]any{"env": "production", "dsn": "postgres://app:new-secret@db/app", "system_identifier": "7311"})
	if r.Status != 200 {
		t.Fatalf("dba update: %d %s", r.Status, r.Raw)
	}
	if strings.Contains(r.Raw, "new-secret") {
		t.Fatalf("DSN secret returned: %s", r.Raw)
	}
	r.data(t, &c)
	if c.Env != "production" || c.DSN != "postgres://app:***@db/app" || c.SystemIdentifier != "7311" {
		t.Fatalf("after update: %+v", c)
	}
	if dsn, err := w.st.ConnectionDSN(context.Background(), c.ID); err != nil || dsn != "postgres://app:new-secret@db/app" {
		t.Fatalf("stored DSN %q %v", dsn, err)
	}
	if r := dba.do("PATCH", path, map[string]any{"env": "staging"}); r.Status != 422 {
		t.Fatalf("duplicate environment name: %d %s", r.Status, r.Raw)
	}
	if !w.audited(t, w.pa.ID, "connection.update", 0) {
		t.Fatal("no connection.update audit row")
	}

	if r := dev.do("DELETE", path, nil); r.Status != 403 || r.code() != "role_required_dba" {
		t.Fatalf("developer delete: %d %s", r.Status, r.Raw)
	}
	if r := dba.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("dba delete: %d %s", r.Status, r.Raw)
	}
	var list []connOut
	dba.do("GET", fmt.Sprintf("/projects/%d/connections", w.pa.ID), nil).data(t, &list)
	for _, x := range list {
		if x.ID == c.ID {
			t.Fatal("deleted connection still listed")
		}
	}
	if !w.audited(t, w.pa.ID, "connection.delete", 0) {
		t.Fatal("no connection.delete audit row")
	}
	w.noSecretInAudit(t, w.pa.ID, "secret")

	// An environment an approval points at cannot be deleted (approvals are never deleted).
	ch, p := w.greenChange(dev, w.pa.ID)
	if r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, w.envA)); r.Status != 200 {
		t.Fatalf("approve: %d %s", r.Status, r.Raw)
	}
	if r := dba.do("DELETE", fmt.Sprintf("/connections/%d", w.envA.ID), nil); r.Status != 409 || r.code() != "connection_in_use" {
		t.Fatalf("delete an approved environment: %d %s", r.Status, r.Raw)
	}
}

func TestBudget_DeleteMakesProofsStale(t *testing.T) {
	w := newWorld(t)
	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")
	ch, _ := w.greenChange(dev, w.pa.ID)
	before, _ := w.st.GetProject(context.Background(), w.pa.ID)
	path := fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, budgetKey)

	if r := dev.do("DELETE", path, nil); r.Status != 403 || r.code() != "role_required_dba" {
		t.Fatalf("developer: %d %s", r.Status, r.Raw)
	}
	if got := w.status(ch.ID); got != "rehearsed_green" {
		t.Fatalf("refused delete changed the status: %s", got)
	}
	r := dba.do("DELETE", path, nil)
	if r.Status != 200 {
		t.Fatalf("dba delete: %d %s", r.Status, r.Raw)
	}
	var left map[string]int64
	r.data(t, &left)
	if _, ok := left[budgetKey]; ok {
		t.Fatal("budget still present")
	}
	if got := w.status(ch.ID); got != "stale" {
		t.Fatalf("change after budget delete: %s, want stale", got)
	}
	after, _ := w.st.GetProject(context.Background(), w.pa.ID)
	if after.InputsRev != before.InputsRev+1 {
		t.Fatalf("inputs_rev %d → %d", before.InputsRev, after.InputsRev)
	}
	if !w.audited(t, w.pa.ID, "budget.delete", 0) || !w.audited(t, w.pa.ID, "change.inputs_changed", ch.ID) {
		t.Fatal("budget.delete or the system stale row is not audited")
	}
	if r := dba.do("DELETE", path, nil); r.Status != 404 {
		t.Fatalf("delete a missing budget: %d %s", r.Status, r.Raw)
	}
}

type connPatchOut struct {
	connOut
	RevokedApprovals int `json:"revoked_approvals"`
}

// A DSN edit revokes the live approvals bound to the environment (one audit
// row each); a display-name edit does not.
func TestConnection_DSNEditRevokesLiveApprovals(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")
	approve := func(env store.Connection) changeOut {
		t.Helper()
		ch, p := w.greenChange(dev, w.pa.ID)
		r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, env))
		if r.Status != 200 {
			t.Fatalf("approve: %d %s", r.Status, r.Raw)
		}
		return ch
	}
	other, err := w.st.CreateConnection(ctx, store.Actor{Kind: store.ActorAdminCLI, Name: "t"}, store.ConnectionInput{ProjectID: w.pa.ID, Env: "qa",
		Kind: store.KindLabTarget, DSN: "postgres://app:x@qa/db", SystemIdentifier: "7399"})
	if err != nil {
		t.Fatal(err)
	}
	bound, unrelated := approve(w.envA), approve(other)
	path := fmt.Sprintf("/connections/%d", w.envA.ID)

	var out connPatchOut
	r := dba.do("PATCH", path, map[string]any{"env": "staging-eu"})
	if r.Status != 200 {
		t.Fatalf("rename: %d %s", r.Status, r.Raw)
	}
	r.data(t, &out)
	if out.RevokedApprovals != 0 || w.status(bound.ID) != "approved" {
		t.Fatalf("a name-only edit revoked approvals: %d, status %s", out.RevokedApprovals, w.status(bound.ID))
	}

	r = dba.do("PATCH", path, map[string]any{"dsn": "postgres://app:rotated@staging-2/db"})
	if r.Status != 200 {
		t.Fatalf("dsn edit: %d %s", r.Status, r.Raw)
	}
	r.data(t, &out)
	if out.RevokedApprovals != 1 {
		t.Fatalf("revoked_approvals %d, want 1", out.RevokedApprovals)
	}
	if got := w.status(bound.ID); got != "stale" {
		t.Fatalf("change with a revoked approval: %s, want stale", got)
	}
	if got := w.status(unrelated.ID); got != "approved" {
		t.Fatalf("approval on another environment touched: %s", got)
	}
	as, _ := w.st.Approvals(ctx, bound.ID)
	if len(as) != 1 || as[0].SupersededAt == nil {
		t.Fatalf("approval not superseded: %+v", as)
	}
	es, _ := w.st.Audit(ctx, store.AuditFilter{ChangeID: bound.ID})
	revoked := 0
	for _, e := range es {
		if e.Action == "approval.revoke" {
			revoked++
			if e.Reason != "connection_dsn_changed" || e.BeforeStatus != "approved" || e.AfterStatus != "stale" || e.ResourceID != fmt.Sprint(as[0].ID) {
				t.Fatalf("revocation audit row: %+v", e)
			}
		}
	}
	if revoked != 1 {
		t.Fatalf("approval.revoke audit rows: %d, want 1", revoked)
	}
	w.noSecretInAudit(t, w.pa.ID, "rotated")

	// Nothing live is left: a second DSN edit revokes nothing.
	r = dba.do("PATCH", path, map[string]any{"dsn": "postgres://app:again@staging-2/db"})
	r.data(t, &out)
	if out.RevokedApprovals != 0 {
		t.Fatalf("second dsn edit revoked %d", out.RevokedApprovals)
	}
}

// A change that was ever rehearsed has a proof even when it is back in linted
// (rehearsed -> stale -> linted) or draft (rehearsed -> rejected -> edit):
// its title, intent and existence are part of that history (approval spec R08, R09).
func TestDraft_HadProofCannotBeEditedOrDeleted(t *testing.T) {
	w := newWorld(t)
	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")
	refused := func(name string, ch changeOut) {
		t.Helper()
		if r := dev.do("PATCH", fmt.Sprintf("/changes/%d", ch.ID), map[string]any{"expected_version": ch.Version, "title": "x"}); r.Status != 409 || r.code() != "invalid_transition" {
			t.Fatalf("%s: title edit %d %s", name, r.Status, r.Raw)
		}
		if r := dba.do("DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", ch.ID, ch.Version), nil); r.Status != 409 || r.code() != "invalid_transition" {
			t.Fatalf("%s: delete %d %s", name, r.Status, r.Raw)
		}
		if r := dev.do("GET", fmt.Sprintf("/changes/%d", ch.ID), nil); r.Status != 200 {
			t.Fatalf("%s: change gone after a refused delete: %d", name, r.Status)
		}
	}

	// rehearsed -> stale (budget change) -> linted
	green, _ := w.greenChange(dev, w.pa.ID)
	if r := dba.do("PUT", fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, budgetKey), map[string]any{"budget_ms": 321}); r.Status != 200 {
		t.Fatalf("budget: %d %s", r.Status, r.Raw)
	}
	var stale changeOut
	dev.do("GET", fmt.Sprintf("/changes/%d", green.ID), nil).data(t, &stale)
	if stale.Status != "stale" {
		t.Fatalf("status %s, want stale", stale.Status)
	}
	linted := dev.step("lint", stale)
	if linted.Status != "linted" {
		t.Fatalf("status %s, want linted", linted.Status)
	}
	refused("stale then linted", linted)

	// rehearsed -> rejected -> edit files -> draft
	w.engine.Queue(proof.VerdictRed)
	// In pa2: pa's budget was just changed, and the fake engine's proofs carry the 200 ms budget.
	red := dev.step("rehearse", dev.step("lint", dev.createChange(w.pa2.ID)))
	r := dba.do("POST", fmt.Sprintf("/changes/%d/reject", red.ID), map[string]any{"expected_version": red.Version, "reason": "locks the table"})
	if r.Status != 200 {
		t.Fatalf("reject: %d %s", r.Status, r.Raw)
	}
	var rejected changeOut
	dev.do("GET", fmt.Sprintf("/changes/%d", red.ID), nil).data(t, &rejected)
	r = dev.do("PUT", fmt.Sprintf("/changes/%d/files", red.ID), map[string]any{"expected_version": rejected.Version, "files": []any{vFile}})
	if r.Status != 200 {
		t.Fatalf("edit files: %d %s", r.Status, r.Raw)
	}
	var draft changeOut
	r.data(t, &draft)
	if draft.Status != "draft" {
		t.Fatalf("status %s, want draft", draft.Status)
	}
	refused("rejected then edited", draft)
}

// R08 and the authz matrix: an agent:propose token may edit the title or
// intent of a draft only when its owner is the author, whatever the owner's
// role; a human token acts as its owner, so a DBA's human token keeps the DBA
// exception.
func TestChange_MetadataEditByTokens(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	dev, agent := w.login("dev@a.test"), w.token(w.agentA) // agentA: agent:propose, owner dbaA, project pa
	patch := func(c *client, ch changeOut) reply {
		return c.do("PATCH", fmt.Sprintf("/changes/%d", ch.ID), map[string]any{"expected_version": ch.Version, "title": "renamed"})
	}

	devDraft := dev.createChange(w.pa.ID)
	if r := patch(agent, devDraft); r.Status != 403 || r.code() != "author_or_dba_required" {
		t.Fatalf("DBA-owned agent on another author's draft: %d %s", r.Status, r.Raw)
	}
	own := agent.createChange(w.pa.ID) // author_owner = dbaA, the token's owner
	if r := patch(agent, own); r.Status != 200 {
		t.Fatalf("agent on its owner's draft: %d %s", r.Status, r.Raw)
	}

	value, h, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.st.CreateToken(ctx, store.Actor{Kind: store.ActorAdminCLI, Name: "t"}, store.TokenInput{OwnerID: w.dbaA.ID,
		ProjectID: w.pa.ID, Scope: store.ScopeHuman, Name: "dba human", Hash: h, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if r := patch(w.token(value), devDraft); r.Status != 200 {
		t.Fatalf("DBA's human token on a developer's draft: %d %s", r.Status, r.Raw)
	}
}

func TestChange_TransactionHeader(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	for _, tc := range []struct {
		name, sql     string
		transactional bool
	}{
		{"header", "-- pgairlock:no-transaction\nSELECT 1;", false},
		{"plain", "SELECT 1;", true},
		{"bom_header", "\ufeff-- pgairlock:no-transaction\nSELECT 1;", false},
		{"bom_plain", "\ufeffSELECT 1;", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := map[string]any{"kind": "V", "name": "V1__test.sql", "sql": tc.sql, "transactional": tc.transactional}
			create := func() reply {
				return dev.do("POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"files": []any{file}})
			}
			r := create()
			if r.Status != 201 {
				t.Fatalf("create: %d %s", r.Status, r.Raw)
			}
			var ch changeOut
			r.data(t, &ch)
			path := fmt.Sprintf("/changes/%d/files", ch.ID)
			assertStored := func(path string) {
				t.Helper()
				var files []FileView
				response := dev.do("GET", path, nil)
				if response.Status != 200 {
					t.Fatalf("read files: %d %s", response.Status, response.Raw)
				}
				response.data(t, &files)
				if len(files) != 1 || files[0].Transactional != tc.transactional || files[0].SQL != tc.sql {
					t.Fatalf("stored files: %+v", files)
				}
			}
			assertStored(path)
			file["transactional"] = !tc.transactional
			r = create()
			if r.Status != 201 {
				t.Fatalf("mismatching create: %d %s", r.Status, r.Raw)
			}
			var mismatched changeOut
			r.data(t, &mismatched)
			assertStored(fmt.Sprintf("/changes/%d/files", mismatched.ID))
			r = dev.do("PUT", path, map[string]any{"expected_version": ch.Version, "files": []any{file}})
			if r.Status != 200 {
				t.Fatalf("mismatching replace: %d %s", r.Status, r.Raw)
			}
			assertStored(path)
		})
	}
}

func TestProject_CreateAndList(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	r := dev.do("POST", "/projects", map[string]any{"team_id": w.teamA.ID, "name": "new-project"})
	if r.Status != 201 || !r.Env.OK {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	var created ProjectView
	r.data(t, &created)
	if created.ID == 0 || created.TeamID != w.teamA.ID || created.Name != "new-project" {
		t.Fatalf("created: %+v", created)
	}
	r = dev.do("GET", "/projects", nil)
	if r.Status != 200 || !r.Env.OK {
		t.Fatalf("list: %d %s", r.Status, r.Raw)
	}
	var projects []ProjectView
	r.data(t, &projects)
	found := false
	for _, p := range projects {
		if p.ID == created.ID && p.TeamID == created.TeamID && p.Name == created.Name {
			found = true
		}
	}
	if !found {
		t.Fatalf("created project absent: %+v", projects)
	}
	for _, name := range []string{"", "   ", "new-project"} {
		t.Run("invalid-name-"+name, func(t *testing.T) {
			r := dev.do("POST", "/projects", map[string]any{"team_id": w.teamA.ID, "name": name})
			var body struct {
				Error struct {
					Fields map[string]string `json:"fields"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(r.Raw), &body); err != nil {
				t.Fatal(err)
			}
			if r.Status != 422 || r.code() != "invalid_input" || body.Error.Fields["name"] == "" {
				t.Errorf("name %q: %d %s", name, r.Status, r.Raw)
			}
		})
	}
	// Names are unique within a team, not globally.
	if r := w.login("dev@b.test").do("POST", "/projects", map[string]any{"team_id": w.teamB.ID, "name": "new-project"}); r.Status != 201 {
		t.Fatalf("same name in another team: %d %s", r.Status, r.Raw)
	}
}

func TestBudget_ValidateInput(t *testing.T) {
	w := newWorld(t)
	dba := w.login("dba@a.test")
	for _, tc := range []struct {
		key        string
		ms, status int
	}{
		{budgetKey, 0, 422}, {budgetKey, -1, 422}, {budgetKey, 1, 200},
		{"read_stall_budget.public.items", 1, 200},
		{"unknown_budget.public.items", 1, 422}, {"write_stall_budget.items", 1, 422},
		{"write_stall_budget..items", 1, 422}, {"write_stall_budget.public.", 1, 422},
		{"write_stall_budget.public.items.extra", 1, 422},
	} {
		t.Run(fmt.Sprintf("%s/%d", tc.key, tc.ms), func(t *testing.T) {
			r := dba.do("PUT", fmt.Sprintf("/projects/%d/budgets/%s", w.pa.ID, tc.key), map[string]any{"budget_ms": tc.ms})
			if r.Status != tc.status || (tc.status == 422 && r.code() != "invalid_input") {
				t.Errorf("%d %s", r.Status, r.Raw)
			}
			if tc.status == 200 {
				var budgets map[string]int64
				r.data(t, &budgets)
				if budgets[tc.key] != int64(tc.ms) {
					t.Errorf("budget not stored: %+v", budgets)
				}
			}
		})
	}
}

func TestChange_FileValidation(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	file := func(kind, name, sql string) map[string]any {
		return map[string]any{"kind": kind, "name": name, "sql": sql, "transactional": true}
	}
	for _, tc := range []struct {
		name   string
		files  []any
		status int
	}{
		{"empty", []any{}, 422},
		{"missing_v", []any{file("U", "U1__test.sql", "SELECT 1;")}, 422},
		{"two_v", []any{vFile, file("V", "V2__test.sql", "SELECT 2;")}, 422},
		{"oversized_v", []any{file("V", "V1__test.sql", strings.Repeat("x", 256*1024+1))}, 422},
		{"oversized_u", []any{vFile, file("U", "U1__test.sql", strings.Repeat("x", 256*1024+1))}, 422},
		{"boundary_per_file", []any{
			file("V", "V1__test.sql", strings.Repeat("x", 256*1024)),
			file("U", "U1__test.sql", strings.Repeat("x", 256*1024)),
		}, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := dev.do("POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"files": tc.files})
			if r.Status != tc.status || (tc.status == 422 && r.code() != "invalid_input") {
				t.Fatalf("create: %d %s", r.Status, r.Raw)
			}
		})
	}
}

func TestChange_AgentAttribution(t *testing.T) {
	w := newWorld(t)
	agent := w.token(w.agentA)
	r := agent.do("POST", fmt.Sprintf("/projects/%d/changes", w.pa.ID), map[string]any{"files": []any{vFile}})
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Raw)
	}
	var created ChangeView
	r.data(t, &created)
	assertAuthor := func(ch ChangeView) {
		t.Helper()
		if ch.AuthorOwner != w.dbaA.ID || ch.AuthorToken == nil || *ch.AuthorToken != w.agentAID || ch.AuthorUser != nil {
			t.Fatalf("agent attribution: owner=%d token=%v user=%v", ch.AuthorOwner, ch.AuthorToken, ch.AuthorUser)
		}
	}
	assertAuthor(created)
	r = agent.do("GET", fmt.Sprintf("/changes/%d", created.ID), nil)
	if r.Status != 200 {
		t.Fatalf("read: %d %s", r.Status, r.Raw)
	}
	var shown ChangeView
	r.data(t, &shown)
	assertAuthor(shown)
}

func TestProject_Rename(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d", w.pa.ID)
	patch := func(c *client, version int, name string) reply {
		return c.do("PATCH", path, map[string]any{"expected_version": version, "name": name})
	}
	for _, tc := range []struct {
		c      *client
		status int
	}{{w.login("dev@b.test"), 404}, {w.token(w.agentA), 403}} {
		if r := patch(tc.c, 1, "renamed"); r.Status != tc.status {
			t.Fatalf("authorization: %d %s", r.Status, r.Raw)
		}
	}
	if r := patch(dev, 1, "renamed"); r.Status != 200 {
		t.Fatalf("rename: %d %s", r.Status, r.Raw)
	}
	var got struct {
		Name    string
		Version int64
	}
	dev.do("GET", path, nil).data(t, &got)
	if got.Name != "renamed" || got.Version != 2 {
		t.Fatalf("renamed: %+v", got)
	}
	if r := patch(dev, 1, "stale"); r.Status != 409 {
		t.Fatalf("stale: %d %s", r.Status, r.Raw)
	}
	for _, name := range []string{"", "   ", w.pa2.Name} {
		r := patch(dev, 2, name)
		var body struct {
			Error struct{ Fields map[string]string }
		}
		json.Unmarshal([]byte(r.Raw), &body)
		if r.Status != 422 || body.Error.Fields["name"] == "" {
			t.Fatalf("invalid name: %d %s", r.Status, r.Raw)
		}
	}
	es, err := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: w.pa.ID})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if e.Action == "project.update" && e.Result == "allowed" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("update audit rows: %d", n)
	}
}

func TestProject_Delete(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d", w.pa.ID)
	ch := dev.createChange(w.pa.ID)
	if r := dev.do("DELETE", path, nil); r.Status != 409 {
		t.Fatalf("active change: %d %s", r.Status, r.Raw)
	}
	if r := dev.do("DELETE", fmt.Sprintf("/changes/%d?expected_version=%d", ch.ID, ch.Version), nil); r.Status != 200 {
		t.Fatal(r.Raw)
	}
	if r := dev.do("DELETE", path, nil); r.Status != 200 {
		t.Fatalf("delete: %d %s", r.Status, r.Raw)
	}
	for _, p := range []string{path, path + "/connections", fmt.Sprintf("/connections/%d", w.envA.ID)} {
		method := "GET"
		if strings.HasPrefix(p, "/connections/") {
			method = "DELETE"
		}
		if r := dev.do(method, p, nil); r.Status != 404 {
			t.Fatalf("deleted resource: %d %s", r.Status, r.Raw)
		}
	}
	var projects []ProjectView
	dev.do("GET", "/projects", nil).data(t, &projects)
	for _, p := range projects {
		if p.ID == w.pa.ID {
			t.Fatal("deleted project listed")
		}
	}
	es, err := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: w.pa.ID})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range es {
		if e.Action == "project.delete" && e.Result == "allowed" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("delete audit rows: %d", n)
	}
}

func TestProject_DeleteStatuses(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, w.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	for _, status := range []string{"draft", "linted", "rehearsed_green", "rehearsed_amber", "rehearsed_red", "approved", "approved_with_exception", "stale", "rejected", "deployed"} {
		t.Run(status, func(t *testing.T) {
			var p ProjectView
			r := dev.do("POST", "/projects", map[string]any{"team_id": w.teamA.ID, "name": status})
			if r.Status != 201 {
				t.Fatal(r.Raw)
			}
			r.data(t, &p)
			ch := dev.createChange(p.ID)
			if _, err := conn.Exec(ctx, `UPDATE change_requests SET status=$2 WHERE id=$1`, ch.ID, status); err != nil {
				t.Fatal(err)
			}
			want := 409
			terminal := status == "rejected" || status == "deployed"
			if terminal {
				want = 200
			}
			r = dev.do("DELETE", fmt.Sprintf("/projects/%d", p.ID), nil)
			if r.Status != want {
				t.Fatalf("delete: %d %s", r.Status, r.Raw)
			}
			var deleted bool
			if err := conn.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM projects WHERE id=$1`, p.ID).Scan(&deleted); err != nil {
				t.Fatal(err)
			}
			if deleted != terminal {
				t.Fatalf("soft delete: %v", deleted)
			}
			if terminal {
				for _, suffix := range []string{"", "/files", "/proof"} {
					if r := dev.do("GET", fmt.Sprintf("/changes/%d%s", ch.ID, suffix), nil); r.Status != 404 {
						t.Fatalf("deleted child: %d %s", r.Status, r.Raw)
					}
				}
			}
		})
	}
}

func TestChange_Idempotency(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
	body := map[string]any{"title": "retry", "intent": "safe retries", "files": []any{vFile}}
	create := func(c *client, path, key string, body any) reply {
		return c.do("POST", path, body, "Idempotency-Key", key)
	}
	first := create(dev, path, "sequential", body)
	if first.Status != 201 {
		t.Fatalf("create: %d %s", first.Status, first.Raw)
	}
	var original changeOut
	first.data(t, &original)
	dev.step("lint", original)
	replay := create(dev, path, "sequential", body)
	if replay.Status != first.Status || replay.Raw != first.Raw {
		t.Fatalf("replay changed: %s / %s", first.Raw, replay.Raw)
	}
	for _, field := range []string{"title", "intent", "files", "transactional"} {
		changed := map[string]any{"title": "retry", "intent": "safe retries", "files": []any{vFile}}
		changed[field] = "changed"
		if field == "files" {
			changed[field] = []any{map[string]any{"kind": "V", "name": "V3__other.sql", "sql": "SELECT 2;", "transactional": false}}
		}
		if field == "transactional" {
			delete(changed, field)
			file := map[string]any{}
			for k, v := range vFile {
				file[k] = v
			}
			file["transactional"] = true
			changed["files"] = []any{file}
		}
		r := create(dev, path, "sequential", changed)
		if r.Status != 409 || r.code() != "idempotency_key_reused" {
			t.Fatalf("%s conflict: %d %s", field, r.Status, r.Raw)
		}
	}
	for _, tc := range []struct {
		c    *client
		path string
	}{
		{w.login("dev2@a.test"), path}, {dev, fmt.Sprintf("/projects/%d/changes", w.pa2.ID)},
	} {
		r := create(tc.c, tc.path, "sequential", body)
		var other changeOut
		r.data(t, &other)
		if r.Status != 201 || other.ID == original.ID {
			t.Fatalf("scope: %s", r.Raw)
		}
	}
	for i := 0; i < 2; i++ {
		r := create(dev, path, "", body)
		var other changeOut
		r.data(t, &other)
		if r.Status != 201 || other.ID == original.ID {
			t.Fatalf("unkeyed: %s", r.Raw)
		}
	}
	// A token and session owned by the same user share the owner namespace.
	dba := w.login("dba@a.test")
	owned := create(dba, path, "owner", body)
	token := create(w.token(w.agentA), path, "owner", body)
	if owned.Status != 201 || token.Status != 201 || owned.Raw != token.Raw {
		t.Fatalf("owner replay: %s / %s", owned.Raw, token.Raw)
	}
}

func TestChange_IdempotencyConcurrent(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
	body := map[string]any{"title": "concurrent", "files": []any{vFile}}
	start := make(chan struct{})
	replies := make(chan reply, 8)
	for i := 0; i < 8; i++ {
		go func() { <-start; replies <- dev.do("POST", path, body, "Idempotency-Key", "concurrent") }()
	}
	close(start)
	first := <-replies
	if first.Status != 201 {
		t.Fatalf("first: %s", first.Raw)
	}
	for i := 1; i < 8; i++ {
		r := <-replies
		if r.Status != 201 || r.Raw != first.Raw {
			t.Errorf("concurrent replay: %s / %s", first.Raw, r.Raw)
		}
	}
	changes, err := w.st.ListChanges(context.Background(), w.pa.ID)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes: %v %v", changes, err)
	}
	entries, err := w.st.Audit(context.Background(), store.AuditFilter{ProjectID: w.pa.ID})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries {
		if e.Action == "change.create" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("create audit count: %d", count)
	}
}

func TestChange_IdempotencyConcurrentConflict(t *testing.T) {
	w := newWorld(t)
	dev := w.login("dev@a.test")
	path := fmt.Sprintf("/projects/%d/changes", w.pa.ID)
	start := make(chan struct{})
	replies := make(chan reply, 2)
	for _, title := range []string{"first", "second"} {
		go func() {
			<-start
			replies <- dev.do("POST", path, map[string]any{"title": title, "files": []any{vFile}}, "Idempotency-Key", "conflict")
		}()
	}
	close(start)
	a, b := <-replies, <-replies
	if a.Status == 409 {
		a, b = b, a
	}
	if a.Status != 201 || b.Status != 409 || b.code() != "idempotency_key_reused" {
		t.Fatalf("concurrent conflict: %s / %s", a.Raw, b.Raw)
	}
	changes, err := w.st.ListChanges(context.Background(), w.pa.ID)
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes: %v %v", changes, err)
	}
}
