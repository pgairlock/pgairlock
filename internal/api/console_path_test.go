//go:build integration

package api

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/proof"
)

// The console's own sequence of calls (web/src/api/http.ts) against a real
// HTTP server that also serves the console on the same origin.
func TestConsolePath_SameOriginLoginRehearseApprove(t *testing.T) {
	w := newWorld(t)

	// The console is served by the same server (same origin as the API).
	resp, err := http.Get(w.srv.URL + "/console/changes")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(page), "pgairlock console") || resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("console index: %d", resp.StatusCode)
	}

	dev, dba := w.login("dev@a.test"), w.login("dba@a.test")
	// After a reload the console recovers its CSRF token from /me.
	dba.csrf = ""
	var me struct {
		UserID    int64             `json:"user_id"`
		Roles     map[string]string `json:"roles"`
		CSRFToken string            `json:"csrf_token"`
	}
	dba.do("GET", "/me", nil).data(t, &me)
	if me.CSRFToken == "" || me.Roles[fmt.Sprint(w.teamA.ID)] != "dba" {
		t.Fatalf("me: %+v", me)
	}
	dba.csrf = me.CSRFToken

	// Queue: projects, then changes per project.
	ch := dev.createChange(w.pa.ID)
	ch = dev.step("lint", ch)
	w.engine.Queue(proof.VerdictRed, proof.VerdictGreen)
	ch = dev.step("rehearse", ch)
	ch = dev.step("rehearse", ch)
	var projects []struct {
		ID int64 `json:"id"`
	}
	dba.do("GET", "/projects", nil).data(t, &projects)
	var queue []changeOut
	dba.do("GET", fmt.Sprintf("/projects/%d/changes", projects[0].ID), nil).data(t, &queue)
	if len(queue) == 0 || queue[0].ID != ch.ID || queue[0].Status != "rehearsed_green" {
		t.Fatalf("queue %+v", queue)
	}
	var shown struct {
		changeOut
		AuthorOwner int64  `json:"author_owner"`
		UpdatedAt   string `json:"updated_at"`
	}
	dba.do("GET", fmt.Sprintf("/changes/%d", ch.ID), nil).data(t, &shown)
	if shown.AuthorOwner != w.devA.ID || shown.UpdatedAt == "" {
		t.Fatalf("change detail lacks author_owner/updated_at: %+v", shown)
	}
	var files []struct {
		Kind string `json:"kind"`
		SHA  string `json:"sha"`
	}
	dba.do("GET", fmt.Sprintf("/changes/%d/files", ch.ID), nil).data(t, &files)
	if len(files) != 1 || !strings.HasPrefix(files[0].SHA, "sha256:") {
		t.Fatalf("files %+v", files)
	}
	var envs []struct {
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
	}
	dba.do("GET", fmt.Sprintf("/projects/%d/connections", w.pa.ID), nil).data(t, &envs)
	p := dba.proof(ch)

	// Decision with the snapshot the DecisionPanel holds and a fresh Idempotency-Key.
	r := dba.do("POST", fmt.Sprintf("/changes/%d/approve", ch.ID), approveBody(ch, p, w.envA), "Idempotency-Key", "console-1")
	if r.Status != 200 {
		t.Fatalf("approve: %d %s", r.Status, r.Raw)
	}
	var after changeOut
	dba.do("GET", fmt.Sprintf("/changes/%d", ch.ID), nil).data(t, &after)
	if after.Status != "approved" {
		t.Fatalf("status %s", after.Status)
	}
}
