//go:build integration

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/store/storetest"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// syncBuffer is a bytes.Buffer safe for the server goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func randHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// dropLabRole drops a lab admin role the engine ran as. The engine creates
// objects as that role (the clone lease table in the maintenance database on
// a fresh server, clone databases), so their ownership moves to the test admin
// and its remaining objects and grants are dropped in every database that
// accepts connections before the role itself goes.
func dropLabRole(t *testing.T, adminDSN, role string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Errorf("cleanup: %v", err)
		return
	}
	defer c.Close(ctx)
	_, _ = c.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1", role)
	rows, err := c.Query(ctx, "SELECT datname FROM pg_database WHERE datallowconn ORDER BY datname")
	if err != nil {
		t.Errorf("cleanup: %v", err)
		return
	}
	dbs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Errorf("cleanup: %v", err)
		return
	}
	id := pgx.Identifier{role}.Sanitize()
	for _, db := range dbs {
		u, err := url.Parse(adminDSN)
		if err != nil {
			t.Errorf("cleanup: %v", err)
			return
		}
		u.Path = "/" + db
		dc, err := pgx.Connect(ctx, u.String())
		if err != nil {
			continue // dropped meanwhile
		}
		if _, err := dc.Exec(ctx, "REASSIGN OWNED BY "+id+" TO CURRENT_USER; DROP OWNED BY "+id); err != nil {
			t.Errorf("cleanup %s: %v", db, err)
		}
		dc.Close(ctx)
	}
	if _, err := c.Exec(ctx, "DROP ROLE IF EXISTS "+id); err != nil {
		t.Errorf("drop role: %v", err)
	}
}

// leakCheck collects every output a user, a log or a PR can see, then asserts
// that no known secret appears in any of them.
type leakCheck struct {
	secrets map[string]string // name → value
	outputs []leakOutput
}

type leakOutput struct{ name, text string }

func (l *leakCheck) add(name, text string) { l.outputs = append(l.outputs, leakOutput{name, text}) }

func (l *leakCheck) assert(t *testing.T) {
	t.Helper()
	for _, o := range l.outputs {
		for sn, sv := range l.secrets {
			for _, form := range []string{sv, url.QueryEscape(sv), url.PathEscape(sv)} {
				if strings.Contains(o.text, form) {
					t.Errorf("secret %s leaks in %s:\n%s", sn, o.name, o.text)
					break
				}
			}
		}
	}
}

// TestSecrets_NeverLeak injects known secrets (the lab admin DSN password, the
// lab role passwords, a project connection DSN password, an API token, a user
// password and PGAIRLOCK_SECRET_KEY) and checks that none of them appears in
// serve's logs, API responses (DSNs masked), the proof (JSON, Markdown, SARIF,
// as served and as written by prove --out), the stored state rows or CLI
// --json output, including the error paths. The console's HTML proof view is
// rendered in the browser from the API responses checked here.
func TestSecrets_NeverLeak(t *testing.T) {
	stateDSN := storetest.NewDatabase(t)
	testDSN := labtest.DSN(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, testDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	t.Setenv(golden.LabPortEnv, fmt.Sprint(admin.Config().Port))
	if err := golden.EnsureTestTemplate(ctx, admin); err != nil {
		t.Fatal(err)
	}
	lc, cfgPath := labtest.Roles(t, admin)

	// A lab admin role whose password is a known secret.
	labRole := "pgairlock_leak_" + randHex(t, 4)
	labPW := "labpw-" + randHex(t, 12)
	if _, err := admin.Exec(ctx, fmt.Sprintf("CREATE ROLE %s LOGIN SUPERUSER PASSWORD '%s'", pgx.Identifier{labRole}.Sanitize(), labPW)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dropLabRole(t, testDSN, labRole) })
	lu, err := url.Parse(testDSN)
	if err != nil {
		t.Fatal(err)
	}
	lu.User = url.UserPassword(labRole, labPW)
	lu.Path = "/postgres"
	labDSN := lu.String()

	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		t.Fatal(err)
	}
	secretKey := base64.StdEncoding.EncodeToString(keyBytes)
	connPW := "connpw-" + randHex(t, 12)
	connPW2 := "connpw2-" + randHex(t, 12)
	sslPW := "sslpw-" + randHex(t, 12)
	userPW := "userpw-" + randHex(t, 12)
	badStatePW := "statepw-" + randHex(t, 12)

	lk := &leakCheck{secrets: map[string]string{
		"lab DSN password":           labPW,
		"lab rehearse role password": lc.Rehearse.Password,
		"lab probe role password":    lc.Probe.Password,
		"connection DSN password":    connPW,
		"connection DSN password 2":  connPW2,
		"connection sslpassword":     sslPW,
		"user password":              userPW,
		"state DSN password":         badStatePW,
		EnvSecretKey:                 secretKey,
		EnvSecretKey + " (hex)":      hex.EncodeToString(keyBytes),
	}}

	queries, err := filepath.Abs("../../lab/queries/v1")
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		EnvSecretKey:             secretKey,
		EnvDatabaseURL:           stateDSN,
		EnvLabDSN:                labDSN,
		"PGAIRLOCK_LAB_TEMPLATE": golden.TestTemplate,
		"PGAIRLOCK_LAB_QUERIES":  queries,
		golden.EnvLabConfig:      cfgPath,
		EnvTemplate:              golden.TestTemplate,
		EnvQueries:               queries,
	}
	getenv := func(k string) string { return env[k] }

	// Everything serve and the API log goes to logs.
	logs := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	// cli runs a command, requires the exit code and records stdout and stderr.
	cli := func(name, stdin string, wantCode int, args ...string) (stdout, stderr string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := Run(ctx, args, Deps{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, OSUser: "op", Getenv: getenv})
		lk.add(name+" stdout", out.String())
		lk.add(name+" stderr", errb.String())
		if code != wantCode {
			t.Fatalf("%s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", name, code, wantCode, out.String(), errb.String())
		}
		return out.String(), errb.String()
	}
	// envOf parses a JSON envelope and requires ok, or the error code and a message fragment.
	envOf := func(name, s string, wantOK bool, errCode, errMsg string) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatalf("%s: not a JSON envelope: %v\n%s", name, err, s)
		}
		if ok, _ := m["ok"].(bool); ok != wantOK {
			t.Fatalf("%s: ok=%v, want %v\n%s", name, m["ok"], wantOK, s)
		}
		if !wantOK {
			e, _ := m["error"].(map[string]any)
			if e["code"] != errCode || !strings.Contains(fmt.Sprint(e["message"]), errMsg) {
				t.Fatalf("%s: error %v, want code %s with %q", name, e, errCode, errMsg)
			}
		}
		return m
	}
	data := func(m map[string]any) map[string]any { d, _ := m["data"].(map[string]any); return d }
	num := func(v any) int64 { f, _ := v.(float64); return int64(f) }
	isSARIF := func(name, s string) {
		t.Helper()
		var v struct {
			Version string            `json:"version"`
			Runs    []json.RawMessage `json:"runs"`
		}
		if err := json.Unmarshal([]byte(s), &v); err != nil || v.Version != "2.1.0" || len(v.Runs) != 1 {
			t.Fatalf("%s: not a SARIF 2.1.0 log (%v):\n%s", name, err, s)
		}
	}
	isGreenProof := func(name, s string) {
		t.Helper()
		var v struct {
			Verdict      string            `json:"verdict"`
			Evaluation   string            `json:"evaluation"`
			Observations []json.RawMessage `json:"observations"`
		}
		// Stall budgets are judged on lock waits (lock_wait/v1), so host noise
		// alone (CPU or I/O starvation of a shared runner) cannot turn this
		// proof red; on failure the reasons say which budget and why.
		if err := json.Unmarshal([]byte(s), &v); err != nil || v.Verdict != "green" || len(v.Observations) == 0 || v.Evaluation != proof.EvalLockWaitV1 {
			var p proof.Proof
			_ = json.Unmarshal([]byte(s), &p)
			_, reasons := proof.Evaluate(p)
			t.Fatalf("%s: not a green lock_wait/v1 proof with observations (%v): reasons %q\n%.2000s", name, err, reasons, s)
		}
	}
	isMarkdownProof := func(name, s string) {
		t.Helper()
		if !strings.HasPrefix(s, "<!-- pgairlock-proof -->") || !strings.Contains(s, "GREEN") {
			t.Fatalf("%s: not a green Markdown proof:\n%s", name, s)
		}
	}

	// Admin setup on the state database.
	cli("admin migrate", "", 0, "admin", "migrate")
	if out, _ := cli("admin team create", "", 0, "admin", "team", "create", "ops"); !strings.HasPrefix(out, "team ") {
		t.Fatalf("team create: %q", out)
	}
	if out, _ := cli("admin project create", "", 0, "admin", "project", "create", "ops", "shop"); !strings.HasPrefix(out, "project ") {
		t.Fatalf("project create: %q", out)
	}
	if out, _ := cli("admin user create", userPW+"\n", 0, "admin", "user", "create", "dba@example.com", "--password-stdin"); !strings.HasPrefix(out, "user ") {
		t.Fatalf("user create: %q", out)
	}
	cli("admin member add", "", 0, "admin", "member", "add", "dba@example.com", "ops", "--role", "dba")
	// The token is printed once by design: stdout must be exactly that token,
	// which alone is exempt; stderr is scanned as is.
	var tout, terr bytes.Buffer
	if code := Run(ctx, []string{"admin", "token", "create", "--owner", "dba@example.com", "--project", "ops/shop", "--scope", "human"},
		Deps{Stdout: &tout, Stderr: &terr, OSUser: "op", Getenv: getenv}); code != 0 {
		t.Fatalf("token create exit %d: %s", code, terr.String())
	}
	token := strings.TrimSuffix(tout.String(), "\n")
	if !strings.HasPrefix(token, auth.TokenPrefix) || strings.ContainsAny(token, " \n") || len(token) < len(auth.TokenPrefix)+32 {
		t.Fatalf("admin token create stdout is not one token: %q", tout.String())
	}
	lk.secrets["API token"] = token
	lk.add("admin token create stdout (issued token removed)", strings.Replace(tout.String(), token, "", 1))
	lk.add("admin token create stderr", terr.String())

	// startServe runs serve with getenv; stop shuts it down and records its output.
	startServe := func(name string, getenv func(string) string) (base string, stop func()) {
		t.Helper()
		sctx, cancel := context.WithCancel(ctx)
		addr := make(chan string, 1)
		done := make(chan int, 1)
		sout, serr := &syncBuffer{}, &syncBuffer{}
		go func() {
			done <- Run(sctx, []string{"serve", "--addr", "127.0.0.1:0"}, Deps{Stdout: sout, Stderr: serr, OSUser: "op", Getenv: getenv,
				OnListen: func(a string) { addr <- a }})
		}()
		select {
		case a := <-addr:
			base = "http://" + a
		case code := <-done:
			t.Fatalf("%s exited %d: %s", name, code, serr.String())
		case <-time.After(30 * time.Second):
			t.Fatalf("%s did not start", name)
		}
		stopped := false
		stop = func() {
			if stopped {
				return
			}
			stopped = true
			cancel()
			select {
			case code := <-done:
				if code != 0 {
					t.Errorf("%s exit %d: %s", name, code, serr.String())
				}
			case <-time.After(10 * time.Second):
				t.Errorf("%s did not stop", name)
			}
			lk.add(name+" stdout", sout.String())
			lk.add(name+" stderr", serr.String())
		}
		t.Cleanup(stop)
		return base, stop
	}
	base, stop := startServe("serve", getenv)

	// request sends one API request (bearer is a token, or a session cookie
	// "pgairlock_session=…") and returns the status, the headers and the body (not recorded).
	request := func(base, method, path string, body any, bearer string) (int, string, string) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(bearer, auth.SessionCookieName+"="):
			req.Header.Set("Cookie", bearer)
		case bearer != "":
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		raw, _ := io.ReadAll(r.Body)
		var hdr strings.Builder
		_ = r.Header.Write(&hdr)
		return r.StatusCode, hdr.String(), string(raw)
	}
	// callAt records the response and requires the status and the envelope
	// (ok for 2xx, else errCode).
	callAt := func(base, method, path string, body any, bearer string, wantStatus int, errCode string) map[string]any {
		t.Helper()
		status, hdr, raw := request(base, method, path, body, bearer)
		name := fmt.Sprintf("%s %s → %d", method, path, status)
		lk.add(name+" response", hdr+"\n"+raw)
		if status != wantStatus {
			t.Fatalf("%s, want %d:\n%s", name, wantStatus, raw)
		}
		return envOf(name, raw, wantStatus < 300, errCode, "")
	}
	call := func(method, path string, body any, bearer string, wantStatus int, errCode string) map[string]any {
		t.Helper()
		return callAt(base, method, path, body, bearer, wantStatus, errCode)
	}

	// A session login with the user's password. The session value is issued
	// once, in the Set-Cookie header; only that header value is exempt.
	status, hdr, raw := request(base, "POST", "/sessions", map[string]any{"email": "dba@example.com", "password": userPW}, "")
	if m := envOf("POST /sessions", raw, true, "", ""); status != 200 || data(m)["csrf_token"] == "" {
		t.Fatalf("login %d: %s", status, raw)
	}
	var session string
	for _, c := range (&http.Response{Header: http.Header{"Set-Cookie": parseSetCookies(hdr)}}).Cookies() {
		if c.Name == auth.SessionCookieName {
			session = c.Value
		}
	}
	if len(session) < 32 || strings.Count(hdr+raw, session) != 1 {
		t.Fatalf("login: the session must be issued once, in Set-Cookie:\n%s\n%s", hdr, raw)
	}
	lk.secrets["session"] = session
	lk.add("POST /sessions response (Set-Cookie value removed)", strings.Replace(hdr, auth.SessionCookieName+"="+session, auth.SessionCookieName+"=", 1)+"\n"+raw)
	sessionCookie := auth.SessionCookieName + "=" + session
	if m := call("GET", "/me", nil, sessionCookie, 200, ""); data(m)["kind"] != "session" {
		t.Fatalf("me (session): %v", m)
	}
	call("GET", fmt.Sprintf("/projects/%d/audit", 1), nil, sessionCookie, 200, "")
	call("POST", "/projects", map[string]any{"team_id": 1, "name": "no-csrf"}, sessionCookie, 403, "csrf_failed")
	m := call("GET", "/projects", nil, token, 200, "")
	projects, _ := m["data"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects %v", m)
	}
	pid := num(projects[0].(map[string]any)["id"])

	// Connections: URL and keyword/value DSNs, an update, and refused inputs.
	conns := fmt.Sprintf("/projects/%d/connections", pid)
	urlDSN := "postgres://app_owner:" + connPW + "@db.example.internal:5432/app?sslmode=verify-full&sslpassword=" + sslPW
	m = call("POST", conns, map[string]any{"env": "prod", "kind": "other", "dsn": urlDSN}, token, 201, "")
	if got := data(m)["dsn"]; got != "postgres://app_owner:***@db.example.internal:5432/app?sslmode=verify-full&sslpassword=***" {
		t.Fatalf("create connection: dsn %v", got)
	}
	connID := num(data(m)["id"])
	kvDSN := "host=db2.example.internal user=app password='" + connPW2 + "' dbname=app"
	if m = call("POST", conns, map[string]any{"env": "stage", "kind": "lab_target", "dsn": kvDSN}, token, 201, ""); data(m)["dsn"] != "host=db2.example.internal user=app password=*** dbname=app" {
		t.Fatalf("create kv connection: dsn %v", data(m)["dsn"])
	}
	call("POST", conns, map[string]any{"env": "bad", "kind": "nope", "dsn": urlDSN}, token, 422, "invalid_input")
	call("POST", conns, map[string]any{"env": "prod", "kind": "other", "dsn": urlDSN}, token, 422, "invalid_input") // duplicate env
	if m = call("POST", conns, map[string]any{"env": "broken", "kind": "other", "dsn": "postgres://app:" + connPW + "@[bad"}, token, 201, ""); data(m)["dsn"] != "(DSN not shown: it does not parse)" {
		t.Fatalf("unparsable DSN shown as %v", data(m)["dsn"])
	}
	if m = call("PATCH", fmt.Sprintf("/connections/%d", connID), map[string]any{"dsn": strings.Replace(urlDSN, connPW, connPW2, 1)}, token, 200, ""); !strings.Contains(fmt.Sprint(data(m)["dsn"]), "app_owner:***@") {
		t.Fatalf("update connection: dsn %v", data(m)["dsn"])
	}
	if list, _ := call("GET", conns, nil, token, 200, "")["data"].([]any); len(list) != 3 {
		t.Fatalf("list connections: %v", list)
	}
	// A token minted over the API is returned once, in data.token; only that
	// value in that field is exempt, the rest of the response is scanned.
	status, hdr, raw = request(base, "POST", fmt.Sprintf("/projects/%d/tokens", pid), map[string]any{"scope": "agent:propose", "expires_in_hours": 1}, token)
	m = envOf("POST /projects/{id}/tokens", raw, true, "", "")
	agentToken, _ := data(m)["token"].(string)
	if status != 201 || !strings.HasPrefix(agentToken, auth.TokenPrefix) {
		t.Fatalf("create token %d: %s", status, raw)
	}
	field := `"token":"` + agentToken + `"`
	if strings.Count(raw, agentToken) != 1 || !strings.Contains(raw, field) {
		t.Fatalf("create token: the token must appear once, in data.token:\n%s", raw)
	}
	lk.secrets["API token (agent)"] = agentToken
	lk.add("POST /projects/{id}/tokens response (data.token removed)", hdr+"\n"+strings.Replace(raw, field, `"token":""`, 1))

	// A change rehearsed on the lab by the agent, then read by the DBA.
	v3 := "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN note text;\n"
	m = call("POST", fmt.Sprintf("/projects/%d/changes", pid), map[string]any{"title": "add note",
		"files": []map[string]any{{"kind": "V", "name": "V3__col.sql", "sql": v3, "transactional": true}}}, agentToken, 201, "")
	cid := num(data(m)["id"])
	m = call("POST", fmt.Sprintf("/changes/%d/lint", cid), map[string]any{"expected_version": num(data(m)["version"])}, agentToken, 200, "")
	status, hdr, raw = request(base, "POST", fmt.Sprintf("/changes/%d/rehearse", cid), map[string]any{"expected_version": num(data(m)["version"])}, agentToken)
	lk.add("POST /changes/{id}/rehearse response", hdr+"\n"+raw)
	if status != 200 {
		t.Fatalf("rehearse %d %s\nlogs:\n%s", status, raw, logs.String())
	}
	envOf("rehearse", raw, true, "", "")
	m = call("GET", fmt.Sprintf("/changes/%d/proof", cid), nil, token, 200, "")
	pb, _ := json.MarshalIndent(data(m)["proof"], "", "  ")
	isGreenProof("served proof", string(pb))
	lk.add("served proof.json", string(pb))
	for _, p := range []string{fmt.Sprintf("/changes/%d", cid), fmt.Sprintf("/changes/%d/files", cid), fmt.Sprintf("/projects/%d/changes", pid),
		fmt.Sprintf("/projects/%d/audit", pid), "/me"} {
		call("GET", p, nil, token, 200, "")
	}
	if audit, _ := call("GET", fmt.Sprintf("/projects/%d/audit", pid), nil, token, 200, "")["data"].([]any); len(audit) == 0 {
		t.Fatal("audit log is empty")
	}
	call("GET", "/me", nil, "pgal_not_a_token", 401, "unauthenticated")
	if m = call("GET", "/me", nil, agentToken, 200, ""); data(m)["scope"] != "agent:propose" {
		t.Fatalf("me (agent): %v", m)
	}
	for _, p := range []string{"/openapi.json", "/console/"} {
		status, hdr, raw := request(base, "GET", p, nil, token)
		lk.add("GET "+p+" response", hdr+"\n"+raw)
		if status != 200 || len(raw) < 100 {
			t.Fatalf("GET %s: %d %.200s", p, status, raw)
		}
	}

	// The proof as served, rendered by the CLI.
	dir := t.TempDir()
	proofPath := filepath.Join(dir, "served-proof.json")
	if err := os.WriteFile(proofPath, pb, 0o600); err != nil {
		t.Fatal(err)
	}
	checkRender := map[string]func(string, string){"md": isMarkdownProof, "sarif": isSARIF, "json": isGreenProof}
	for _, f := range []string{"md", "sarif", "json"} {
		out, _ := cli("prove --format "+f, "", 0, "prove", "--proof", proofPath, "--format", f)
		checkRender[f]("prove --format "+f, out)
		out, _ = cli("prove --json --format "+f, "", 0, "prove", "--json", "--proof", proofPath, "--format", f)
		d := data(envOf("prove --json --format "+f, out, true, "", ""))
		if d["format"] != f || d["verdict"] != "green" {
			t.Fatalf("prove --json --format %s: %v", f, d)
		}
		checkRender[f]("prove --json --format "+f+" content", fmt.Sprint(d["content"]))
	}

	// The local commands against the same lab: proof files and --json envelopes.
	v3Path := filepath.Join(dir, "V3__col.sql")
	if err := os.WriteFile(v3Path, []byte(v3), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	stdout, _ := cli("prove --json --out", "", 0, "prove", "--json", "--out", out, "--lab-config", cfgPath, "--", v3Path)
	if d := data(envOf("prove --json --out", stdout, true, "", "")); d["verdict"] != "green" {
		t.Fatalf("prove --json --out: %v", d)
	}
	for f, check := range map[string]func(string, string){outProof: isGreenProof, outMarkdown: isMarkdownProof, outSARIF: isSARIF} {
		b, err := os.ReadFile(filepath.Join(out, f))
		if err != nil {
			t.Fatal(err)
		}
		check("prove --out "+f, string(b))
		lk.add("prove --out "+f, string(b))
	}
	stdout, _ = cli("rehearse --json", "", 0, "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path)
	d := data(envOf("rehearse --json", stdout, true, "", ""))
	pj, _ := json.Marshal(d["proof"])
	isGreenProof("rehearse --json data.proof", string(pj))
	stdout, _ = cli("lint --json", "", 0, "lint", "--json", v3Path)
	if d := data(envOf("lint --json", stdout, true, "", "")); num(d["files"]) != 1 {
		t.Fatalf("lint --json: %v", d)
	}
	stdout, _ = cli("plan --json", "", 0, "plan", "--json", v3Path)
	envOf("plan --json", stdout, true, "", "")

	// Error paths that carry a DSN: each must fail the intended way.
	wrongPW := *lu
	wrongPW.User = url.UserPassword(labRole, labPW+"-wrong")
	lab := []string{"--json", "--lab-config", cfgPath}
	for _, c := range []struct {
		name, dsn, code, msg string
		exit                 int
	}{
		{"wrong lab password", wrongPW.String(), "environment", "password authentication failed", 5},
		{"not a lab", "postgres://" + labRole + ":" + labPW + "@198.51.100.7:5432/postgres", "policy_refused", `refusing host "198.51.100.7"`, 4},
		{"unparsable URL lab DSN", "postgres://" + labRole + ":" + labPW + "@127.0.0.1:" + lu.Port() + "/postgres?sslmode=bogus", "usage", "invalid lab DSN", 2},
		{"unparsable keyword/value lab DSN", "host=127.0.0.1 port=" + lu.Port() + " dbname=postgres user=" + labRole + " password=" + labPW + " sslmode=bogus",
			"usage", "invalid lab DSN", 2},
		{"unparsable lab DSN, password parameter", "postgres://" + labRole + "@127.0.0.1:" + lu.Port() + "/postgres?password=" + labPW + "&sslmode=bogus",
			"usage", "invalid lab DSN", 2},
	} {
		name := "rehearse --json " + c.name
		stdout, _ := cli(name, "", c.exit, append([]string{"rehearse", "--file", v3Path, "--lab-dsn", c.dsn}, lab...)...)
		envOf(name, stdout, false, c.code, c.msg)
	}
	stdout, _ = cli("prove --json wrong lab password", "", 5, append([]string{"prove", "--out", filepath.Join(dir, "out2"), "--lab-dsn", wrongPW.String()},
		append(lab, "--", v3Path)...)...)
	envOf("prove --json wrong lab password", stdout, false, "environment", "password authentication failed")
	badState := "postgres://op:" + badStatePW + "@127.0.0.1:1/state?connect_timeout=2"
	for _, c := range []struct {
		name string
		args []string
	}{
		{"serve unreachable state database", []string{"serve", "--addr", "127.0.0.1:0", "--database-url", badState}},
		{"admin unreachable state database", []string{"admin", "team", "list", "--database-url", badState}},
	} {
		if _, stderr := cli(c.name, "", 5, c.args...); !strings.Contains(stderr, "failed to connect to `user=op database=state`") {
			t.Fatalf("%s: stderr %q", c.name, stderr)
		}
	}

	// A rehearsal that fails inside the engine (the lab rejects the password):
	// the server answers the documented 500 envelope and logs the error.
	badEnv := map[string]string{}
	for k, v := range env {
		badEnv[k] = v
	}
	badEnv[EnvLabDSN] = wrongPW.String()
	badBase, badStop := startServe("serve with a wrong lab password", func(k string) string { return badEnv[k] })
	m = call("POST", fmt.Sprintf("/projects/%d/changes", pid), map[string]any{"title": "again",
		"files": []map[string]any{{"kind": "V", "name": "V4__col.sql", "sql": v3, "transactional": true}}}, agentToken, 201, "")
	cid2 := num(data(m)["id"])
	m = callAt(badBase, "POST", fmt.Sprintf("/changes/%d/lint", cid2), map[string]any{"expected_version": num(data(m)["version"])}, agentToken, 200, "")
	mark := len(logs.String())
	m = callAt(badBase, "POST", fmt.Sprintf("/changes/%d/rehearse", cid2), map[string]any{"expected_version": num(data(m)["version"])}, agentToken, 500, "internal")
	if e, _ := m["error"].(map[string]any); e["message"] != "internal error" {
		t.Fatalf("failed rehearsal: %v", m)
	}
	failLogs := logs.String()[mark:]
	reqID := fmt.Sprint(m["diagnostics"].(map[string]any)["request_id"])
	if !strings.Contains(failLogs, `msg="request failed" request_id=`+reqID) || !strings.Contains(failLogs, "password authentication failed") {
		t.Fatalf("the failed rehearsal was not logged with its request id; logs from the request on:\n%s", failLogs)
	}
	lk.add("logs of the failed rehearsal", failLogs)
	badStop()
	stop()

	// What the server stored: connections hold only the sealed DSN and its
	// mask, users an Argon2id hash, the other rows no secret.
	st, err := pgx.Connect(ctx, stateDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(ctx)
	for _, table := range []string{"users", "connections", "audit_log", "api_tokens", "sessions", "runs", "proofs", "observations"} {
		var rows string
		if err := st.QueryRow(ctx, "SELECT coalesce(json_agg(t)::text, '') FROM "+pgx.Identifier{table}.Sanitize()+" t").Scan(&rows); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if rows == "" && table != "runs" {
			t.Fatalf("state table %s is empty", table)
		}
		lk.add("state table "+table, rows)
	}
	var sessionHash []byte
	if err := st.QueryRow(ctx, "SELECT token_hash FROM sessions").Scan(&sessionHash); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sessionHash, auth.HashToken(session)) {
		t.Fatalf("sessions.token_hash is not the SHA-256 of the issued session: %x", sessionHash)
	}
	var hash string
	if err := st.QueryRow(ctx, "SELECT password_hash FROM users WHERE email = 'dba@example.com'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("password_hash is not Argon2id: %q", hash)
	}
	if ok, err := auth.VerifyPassword(hash, userPW); !ok || err != nil {
		t.Fatalf("password_hash does not validate the password: %v %v", ok, err)
	}
	if ok, _ := auth.VerifyPassword(hash, userPW+"x"); ok {
		t.Fatal("password_hash validates a wrong password")
	}
	lk.add("logs (slog)", logs.String())
	lk.assert(t)
}

// parseSetCookies returns the Set-Cookie values of a header block written by http.Header.Write.
func parseSetCookies(hdr string) []string {
	var out []string
	for _, line := range strings.Split(hdr, "\r\n") {
		if v, ok := strings.CutPrefix(line, "Set-Cookie: "); ok {
			out = append(out, v)
		}
	}
	return out
}
