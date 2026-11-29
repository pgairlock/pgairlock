//go:build integration

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
)

type harness struct {
	t   *testing.T
	dsn string
}

func (h harness) run(stdin string, args ...string) (string, int) {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := Run(context.Background(), append([]string{"admin", "--database-url", h.dsn}, args...), Deps{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, OSUser: "operator",
		Now: func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) },
	})
	if code != 0 {
		h.t.Logf("stderr: %s", errb.String())
	}
	return out.String(), code
}

func (h harness) mustRun(stdin string, args ...string) string {
	h.t.Helper()
	out, code := h.run(stdin, args...)
	if code != 0 {
		h.t.Fatalf("%v exited %d", args, code)
	}
	return out
}

func openStore(t *testing.T, dsn string) *store.Store {
	s, err := store.Open(context.Background(), dsn, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// Z-AC9: grant and revoke are audited as admin_cli and take effect on the next request.
func TestAdminCLI_GrantRevokeAudited(t *testing.T) {
	h := harness{t, storetest.NewDatabase(t)}
	ctx := context.Background()
	h.mustRun("", "migrate")
	h.mustRun("", "migrate") // idempotent
	h.mustRun("", "team", "create", "team-a")
	h.mustRun("hunter2-correct-horse\n", "user", "create", "u1@a.test", "--password-stdin")
	h.mustRun("", "member", "add", "u1@a.test", "team-a", "--role", "dba")

	s := openStore(t, h.dsn)
	u, err := s.UserByEmail(ctx, "u1@a.test")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := auth.VerifyPassword(u.PasswordHash, "hunter2-correct-horse"); !ok || err != nil {
		t.Fatalf("password from stdin not stored as argon2id: %v", err)
	}
	team, _ := s.TeamByName(ctx, "team-a")
	roles, _ := s.Roles(ctx, u.ID)
	if roles[team.ID] != store.RoleDBA {
		t.Fatalf("roles %v", roles)
	}
	h.mustRun("", "project", "create", "team-a", "pa")
	p, err := s.ProjectByName(ctx, team.ID, "pa")
	if err != nil {
		t.Fatal(err)
	}
	principal := func() auth.Principal {
		r, _ := s.Roles(ctx, u.ID)
		return auth.Principal{Kind: auth.PrincipalSession, UserID: u.ID, Roles: r}
	}
	res := auth.Resource{Exists: true, ProjectID: p.ID, TeamID: team.ID}
	if err := auth.Authorize(principal(), auth.RouteBudgetSet, res); err != nil {
		t.Fatalf("dba before revoke: %v", err)
	}
	h.mustRun("", "role", "revoke", "u1@a.test", "team-a")
	if err := auth.Authorize(principal(), auth.RouteProjectRead, res); err == nil {
		t.Fatal("request after role revoke was allowed")
	}
	h.mustRun("", "role", "grant", "u1@a.test", "team-a", "developer")
	if r, _ := s.Roles(ctx, u.ID); r[team.ID] != store.RoleDeveloper {
		t.Fatalf("role grant: %v", r)
	}

	entries, err := s.Audit(ctx, store.AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, e := range entries {
		if e.ActorKind != "admin_cli" || e.ActorName != "admin_cli:operator" {
			t.Errorf("audit entry %s by %s/%s", e.Action, e.ActorKind, e.ActorName)
		}
		actions[e.Action] = true
	}
	for _, a := range []string{"team.create", "user.create", "member.add", "member.remove", "project.create"} {
		if !actions[a] {
			t.Errorf("no audit entry for %s", a)
		}
	}
}

func TestAdminCLI_TokenCreatePrintsOnce(t *testing.T) {
	h := harness{t, storetest.NewDatabase(t)}
	ctx := context.Background()
	h.mustRun("", "migrate")
	h.mustRun("", "team", "create", "team-a")
	h.mustRun("pw-for-dev\n", "user", "create", "dev@a.test", "--password-stdin")
	h.mustRun("", "member", "add", "dev@a.test", "team-a", "--role", "developer")
	h.mustRun("", "project", "create", "team-a", "pa")
	out := h.mustRun("", "token", "create", "--owner", "dev@a.test", "--project", "team-a/pa", "--scope", "agent:propose", "--name", "ci-agent")
	value := strings.TrimSpace(out)
	if !strings.HasPrefix(value, auth.TokenPrefix) || strings.Count(out, auth.TokenPrefix) != 1 {
		t.Fatalf("output must be the token exactly once, got %q", out)
	}
	s := openStore(t, h.dsn)
	tok, err := auth.ResolveToken(ctx, s, value, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if tok.Scope != store.ScopeAgentPropose || tok.Name != "ci-agent" {
		t.Fatalf("token %+v", tok)
	}
	if d := tok.ExpiresAt.Sub(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)); d != 30*24*time.Hour {
		t.Fatalf("default expiry %s", d)
	}
	// the value itself is not stored anywhere
	var n int
	if err := storePool(t, h.dsn).QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE position($1 in coalesce(reason,'') || resource_id) > 0`, value).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token value found in audit log (%d, %v)", n, err)
	}

	for name, args := range map[string][]string{
		"bad scope":         {"token", "create", "--owner", "dev@a.test", "--project", "team-a/pa", "--scope", "admin"},
		"expiry over 90d":   {"token", "create", "--owner", "dev@a.test", "--project", "team-a/pa", "--scope", "human", "--expires", "2400h"},
		"unknown project":   {"token", "create", "--owner", "dev@a.test", "--project", "team-a/nope", "--scope", "human"},
		"owner not in team": {"token", "create", "--owner", "ghost@a.test", "--project", "team-a/pa", "--scope", "human"},
	} {
		if out, code := h.run("", args...); code == 0 || strings.Contains(out, auth.TokenPrefix) {
			t.Errorf("%s: exit %d, out %q", name, code, out)
		}
	}
}

func TestAdminCLI_UsageErrors(t *testing.T) {
	h := harness{t, storetest.NewDatabase(t)}
	h.mustRun("", "migrate")
	h.mustRun("", "team", "create", "team-a")
	for name, tc := range map[string]struct {
		stdin string
		args  []string
		code  int
	}{
		"password without stdin flag": {"", []string{"user", "create", "x@a.test"}, 2},
		"empty password":              {"\n", []string{"user", "create", "x@a.test", "--password-stdin"}, 2},
		"bad role":                    {"", []string{"member", "add", "x@a.test", "team-a", "--role", "owner"}, 2},
		"unknown subcommand":          {"", []string{"teams", "delete"}, 2},
	} {
		if _, code := h.run(tc.stdin, tc.args...); code != tc.code {
			t.Errorf("%s: exit %d, want %d", name, code, tc.code)
		}
	}
	var out, errb bytes.Buffer
	if code := Run(context.Background(), []string{"admin", "team", "list"}, Deps{Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" }}); code != 2 {
		t.Errorf("missing database url: exit %d", code)
	}
}

func storePool(t *testing.T, dsn string) *pgx.Conn {
	c, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
