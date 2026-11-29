//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pgairlock/pgairlock/internal/app"
	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

const budgetKey = "write_stall_budget.public.customer_interactions"

// world is two teams with a developer and a DBA each, two projects in team A,
// one in team B, environments, an agent token owned by DBA A for project PA.
type world struct {
	t            *testing.T
	srv          *httptest.Server
	st           *store.Store
	dsn          string
	engine       *app.FakeEngine
	teamA, teamB store.Team
	devA, dbaA   store.User
	devB, dbaB   store.User
	pa, pa2, pb  store.Project
	envA, envB   store.Connection
	agentA       string // agent:propose token value (owner dbaA, project PA)
	agentAID     int64
	clock        *fakeClock // the app's clock: real time plus an offset tests can advance
}

// fakeClock is real time shifted by an offset that a test moves forward.
type fakeClock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset += d
}

const password = "correct horse battery staple"

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	sealer, _ := store.NewAESSealer(bytes.Repeat([]byte{9}, 32))
	st, err := store.Open(ctx, dsn, store.Options{Sealer: sealer})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	w := &world{t: t, st: st, dsn: dsn, engine: &app.FakeEngine{}}
	admin := store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:test"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hash, err := auth.HashPassword(password)
	must(err)
	w.teamA, err = st.CreateTeam(ctx, admin, "team-a")
	must(err)
	w.teamB, err = st.CreateTeam(ctx, admin, "team-b")
	must(err)
	user := func(email string, team store.Team, role string) store.User {
		u, err := st.CreateUser(ctx, admin, email, hash)
		must(err)
		must(st.AddMember(ctx, admin, u.ID, team.ID, role))
		return u
	}
	w.devA, w.dbaA = user("dev@a.test", w.teamA, store.RoleDeveloper), user("dba@a.test", w.teamA, store.RoleDBA)
	user("dev2@a.test", w.teamA, store.RoleDeveloper) // a second developer: not the author of devA's changes
	w.devB, w.dbaB = user("dev@b.test", w.teamB, store.RoleDeveloper), user("dba@b.test", w.teamB, store.RoleDBA)
	w.pa, err = st.CreateProject(ctx, admin, w.teamA.ID, "pa")
	must(err)
	w.pa2, err = st.CreateProject(ctx, admin, w.teamA.ID, "pa2")
	must(err)
	w.pb, err = st.CreateProject(ctx, admin, w.teamB.ID, "pb")
	must(err)
	env := func(p store.Project) store.Connection {
		c, err := st.CreateConnection(ctx, admin, store.ConnectionInput{ProjectID: p.ID, Env: "staging", Kind: store.KindLabTarget,
			DSN: "postgres://app:s3cret@staging/db", SystemIdentifier: fmt.Sprintf("73%d", p.ID)})
		must(err)
		return c
	}
	w.envA, w.envB = env(w.pa), env(w.pb)
	env(w.pa2)
	for _, p := range []store.Project{w.pa, w.pa2, w.pb} {
		must(st.SetBudget(ctx, admin, p.ID, budgetKey, 200))
	}
	value, h, err := auth.NewToken()
	must(err)
	tok, err := st.CreateToken(ctx, admin, store.TokenInput{OwnerID: w.dbaA.ID, ProjectID: w.pa.ID, Scope: store.ScopeAgentPropose,
		Name: "agent", Hash: h, ExpiresAt: time.Now().Add(time.Hour)})
	must(err)
	w.agentA, w.agentAID = value, tok.ID

	w.clock = &fakeClock{}
	a := app.New(st, w.engine)
	a.Now = w.clock.Now
	server := New(a, Options{Web: consoleFS, InsecureCookies: true})
	w.srv = httptest.NewServer(server.Handler())
	t.Cleanup(w.srv.Close)
	return w
}

// client is a logged-in browser (cookies + CSRF header) or a bearer token.
type client struct {
	w      *world
	name   string
	http   *http.Client
	csrf   string
	bearer string
}

type reply struct {
	Status int
	Env    struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	Raw string
}

func (r reply) code() string {
	if r.Env.Error == nil {
		return ""
	}
	return r.Env.Error.Code
}

func (r reply) data(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Env.Data, v); err != nil {
		t.Fatalf("decode data %s: %v", r.Raw, err)
	}
}

func (w *world) login(email string) *client {
	w.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{w: w, name: email, http: &http.Client{Jar: jar}}
	r := c.do("POST", "/sessions", map[string]string{"email": email, "password": password})
	if r.Status != 200 {
		w.t.Fatalf("login %s: %d %s", email, r.Status, r.Raw)
	}
	var d struct {
		CSRFToken string `json:"csrf_token"`
	}
	r.data(w.t, &d)
	c.csrf = d.CSRFToken
	return c
}

func (w *world) token(value string) *client {
	return &client{w: w, name: "token", http: &http.Client{}, bearer: value}
}

func (c *client) do(method, path string, body any, headers ...string) reply {
	c.w.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.w.srv.URL+path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.w.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	r := reply{Status: resp.StatusCode, Raw: string(raw)}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &r.Env); err != nil {
			c.w.t.Fatalf("%s %s: response is not an envelope: %s", method, path, raw)
		}
	}
	return r
}

type changeOut struct {
	ID          int64  `json:"id"`
	Status      string `json:"status"`
	Version     int64  `json:"version"`
	ProofDigest string `json:"proof_digest"`
	ManifestSHA string `json:"manifest_sha"`
}

var vFile = map[string]any{"kind": "V", "name": "V2__idx.sql", "transactional": false,
	"sql": "CREATE INDEX CONCURRENTLY customer_interactions_customer_id_idx ON public.customer_interactions (customer_id);"}

func (c *client) createChange(project int64) changeOut {
	c.w.t.Helper()
	r := c.do("POST", fmt.Sprintf("/projects/%d/changes", project), map[string]any{"title": "index", "files": []any{vFile}})
	if r.Status != 201 {
		c.w.t.Fatalf("create change: %d %s", r.Status, r.Raw)
	}
	var out changeOut
	r.data(c.w.t, &out)
	return out
}

func (c *client) step(action string, ch changeOut) changeOut {
	c.w.t.Helper()
	r := c.do("POST", fmt.Sprintf("/changes/%d/%s", ch.ID, action), map[string]any{"expected_version": ch.Version})
	if r.Status != 200 {
		c.w.t.Fatalf("%s: %d %s", action, r.Status, r.Raw)
	}
	var out changeOut
	r.data(c.w.t, &out)
	return out
}

type proofOut struct {
	Proof           proof.Proof `json:"proof"`
	SourceSchemaSHA string      `json:"source_schema_sha"`
}

func (c *client) proof(ch changeOut) proofOut {
	c.w.t.Helper()
	r := c.do("GET", fmt.Sprintf("/changes/%d/proof", ch.ID), nil)
	if r.Status != 200 {
		c.w.t.Fatalf("proof: %d %s", r.Status, r.Raw)
	}
	var p proofOut
	r.data(c.w.t, &p)
	return p
}

func approveBody(ch changeOut, p proofOut, env store.Connection) map[string]any {
	return map[string]any{"proof_digest": p.Proof.ProofDigest, "manifest_sha": p.Proof.ManifestSHA, "environment_id": env.ID,
		"expected_from_schema_sha": p.SourceSchemaSHA, "expected_version": ch.Version}
}

// greenChange drives a change by author to rehearsed_green in project.
func (w *world) greenChange(author *client, project int64) (changeOut, proofOut) {
	w.engine.Queue(proof.VerdictGreen)
	ch := author.step("rehearse", author.step("lint", author.createChange(project)))
	return ch, author.proof(ch)
}

// admin runs the real CLI because importing cli here would create an import cycle.
func (w *world) admin(stdin string, args ...string) {
	w.t.Helper()
	cmd := exec.Command("go", append([]string{"run", "../../cmd/pgairlock", "admin", "--database-url", w.dsn}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("admin CLI: %v: %s", err, out)
	}
}
