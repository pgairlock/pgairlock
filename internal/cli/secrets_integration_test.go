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

	"github.com/pgairlock/pgairlock/internal/store/storetest"
	"github.com/pgairlock/pgairlock/lab/golden"
	"github.com/pgairlock/pgairlock/lab/labtest"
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
	testDSN := os.Getenv(storetest.EnvDSN)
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
	cfgPath := labtest.RolesConfigPath()
	lc, err := golden.EnsureRoles(ctx, admin, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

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

	cli := func(name string, stdin string, args ...string) (string, int) {
		t.Helper()
		var out, errb bytes.Buffer
		code := Run(ctx, args, Deps{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, OSUser: "op", Getenv: getenv})
		lk.add(name+" stdout", out.String())
		lk.add(name+" stderr", errb.String())
		return out.String(), code
	}

	// Admin setup on the state database.
	if _, code := cli("admin migrate", "", "admin", "migrate"); code != 0 {
		t.Fatalf("admin migrate exit %d", code)
	}
	for _, args := range [][]string{
		{"admin", "team", "create", "ops"},
		{"admin", "project", "create", "ops", "shop"},
	} {
		if _, code := cli(strings.Join(args, " "), "", args...); code != 0 {
			t.Fatalf("%v exit %d", args, code)
		}
	}
	if _, code := cli("admin user create", userPW+"\n", "admin", "user", "create", "dba@example.com", "--password-stdin"); code != 0 {
		t.Fatalf("user create exit %d", code)
	}
	if _, code := cli("admin member add", "", "admin", "member", "add", "dba@example.com", "ops", "--role", "dba"); code != 0 {
		t.Fatalf("member add exit %d", code)
	}
	// The token is printed once by design; that output is not checked for it.
	var tout, terr bytes.Buffer
	if code := Run(ctx, []string{"admin", "token", "create", "--owner", "dba@example.com", "--project", "ops/shop", "--scope", "human"},
		Deps{Stdout: &tout, Stderr: &terr, OSUser: "op", Getenv: getenv}); code != 0 {
		t.Fatalf("token create exit %d: %s", code, terr.String())
	}
	token := strings.TrimSpace(tout.String())
	lk.secrets["API token"] = token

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
			case <-done:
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

	callAt := func(base, method, path string, body any, bearer string) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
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
		lk.add(method+" "+path+" response", hdr.String()+"\n"+string(raw))
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return r.StatusCode, m
	}
	call := func(method, path string, body any, bearer string) (int, map[string]any) {
		t.Helper()
		return callAt(base, method, path, body, bearer)
	}
	data := func(m map[string]any) map[string]any { d, _ := m["data"].(map[string]any); return d }
	num := func(v any) int64 { f, _ := v.(float64); return int64(f) }

	// A session login with the user's password.
	if code, m := call("POST", "/sessions", map[string]any{"email": "dba@example.com", "password": userPW}, ""); code != 200 {
		t.Fatalf("login %d %v", code, m)
	}
	code, m := call("GET", "/projects", nil, token)
	if code != 200 {
		t.Fatalf("projects %d %v", code, m)
	}
	projects, _ := m["data"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects %v", m)
	}
	pid := num(projects[0].(map[string]any)["id"])

	// Connections: URL and keyword/value DSNs, an update, and a refused input.
	urlDSN := "postgres://app_owner:" + connPW + "@db.example.internal:5432/app?sslmode=verify-full&sslpassword=" + sslPW
	code, m = call("POST", fmt.Sprintf("/projects/%d/connections", pid), map[string]any{"env": "prod", "kind": "other", "dsn": urlDSN}, token)
	if code != 201 || !strings.Contains(fmt.Sprint(data(m)["dsn"]), "***") {
		t.Fatalf("create connection %d %v", code, m)
	}
	connID := num(data(m)["id"])
	kvDSN := "host=db2.example.internal user=app password='" + connPW2 + "' dbname=app"
	if code, m = call("POST", fmt.Sprintf("/projects/%d/connections", pid), map[string]any{"env": "stage", "kind": "lab_target", "dsn": kvDSN}, token); code != 201 {
		t.Fatalf("create kv connection %d %v", code, m)
	}
	call("POST", fmt.Sprintf("/projects/%d/connections", pid), map[string]any{"env": "bad", "kind": "nope", "dsn": urlDSN}, token)
	call("POST", fmt.Sprintf("/projects/%d/connections", pid), map[string]any{"env": "prod", "kind": "other", "dsn": urlDSN}, token) // duplicate env
	call("POST", fmt.Sprintf("/projects/%d/connections", pid), map[string]any{"env": "broken", "kind": "other",
		"dsn": "postgres://app:" + connPW + "@[bad"}, token) // does not parse
	if code, m = call("PATCH", fmt.Sprintf("/connections/%d", connID), map[string]any{"dsn": strings.Replace(urlDSN, connPW, connPW2, 1)}, token); code != 200 {
		t.Fatalf("update connection %d %v", code, m)
	}
	if code, m = call("GET", fmt.Sprintf("/projects/%d/connections", pid), nil, token); code != 200 {
		t.Fatalf("list connections %d %v", code, m)
	}
	// A token minted over the API is returned once by design; it must not appear anywhere else.
	code, m = call("POST", fmt.Sprintf("/projects/%d/tokens", pid), map[string]any{"scope": "agent:propose", "expires_in_hours": 1}, token)
	if code != 201 {
		t.Fatalf("create token %d %v", code, m)
	}
	lk.outputs = lk.outputs[:len(lk.outputs)-1]
	agentToken := fmt.Sprint(data(m)["token"])
	lk.secrets["API token (agent)"] = agentToken

	// A change rehearsed on the lab by the agent, then read by the DBA.
	v3 := "SET lock_timeout = '50ms';\nALTER TABLE customer_interactions ADD COLUMN note text;\n"
	code, m = call("POST", fmt.Sprintf("/projects/%d/changes", pid), map[string]any{"title": "add note",
		"files": []map[string]any{{"kind": "V", "name": "V3__col.sql", "sql": v3, "transactional": true}}}, agentToken)
	if code != 201 {
		t.Fatalf("create change %d %v", code, m)
	}
	cid := num(data(m)["id"])
	if code, m = call("POST", fmt.Sprintf("/changes/%d/lint", cid), map[string]any{"expected_version": num(data(m)["version"])}, agentToken); code != 200 {
		t.Fatalf("lint %d %v", code, m)
	}
	if code, m = call("POST", fmt.Sprintf("/changes/%d/rehearse", cid), map[string]any{"expected_version": num(data(m)["version"])}, agentToken); code != 200 {
		t.Fatalf("rehearse %d %v\nlogs:\n%s", code, m, logs.String())
	}
	code, m = call("GET", fmt.Sprintf("/changes/%d/proof", cid), nil, token)
	if code != 200 {
		t.Fatalf("proof %d %v", code, m)
	}
	pb, _ := json.MarshalIndent(data(m)["proof"], "", "  ")
	for _, p := range []string{fmt.Sprintf("/changes/%d", cid), fmt.Sprintf("/changes/%d/files", cid), fmt.Sprintf("/projects/%d/changes", pid),
		fmt.Sprintf("/projects/%d/audit", pid), "/me", "/openapi.json", "/console/"} {
		call("GET", p, nil, token)
	}
	call("GET", "/me", nil, "pgairlock_not_a_token")
	call("GET", "/me", nil, agentToken)

	// The proof as served, rendered by the CLI.
	dir := t.TempDir()
	proofPath := filepath.Join(dir, "served-proof.json")
	if err := os.WriteFile(proofPath, pb, 0o600); err != nil {
		t.Fatal(err)
	}
	lk.add("served proof.json", string(pb))
	for _, f := range []string{"md", "sarif", "json"} {
		cli("prove --format "+f, "", "prove", "--proof", proofPath, "--format", f)
		cli("prove --json --format "+f, "", "prove", "--json", "--proof", proofPath, "--format", f)
	}

	// The local commands against the same lab: proof files and --json envelopes.
	v3Path := filepath.Join(dir, "V3__col.sql")
	if err := os.WriteFile(v3Path, []byte(v3), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if _, code := cli("prove --json --out", "", "prove", "--json", "--out", out, "--lab-config", cfgPath, "--", v3Path); code != 0 {
		t.Fatalf("prove --out exit %d: %v", code, lk.outputs[len(lk.outputs)-2:])
	}
	for _, f := range []string{outProof, outMarkdown, outSARIF} {
		b, err := os.ReadFile(filepath.Join(out, f))
		if err != nil {
			t.Fatal(err)
		}
		lk.add("prove --out "+f, string(b))
	}
	cli("rehearse --json", "", "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path)
	cli("lint --json", "", "lint", "--json", v3Path)
	cli("plan --json", "", "plan", "--json", v3Path)

	// Error paths that carry a DSN.
	wrongPW := *lu
	wrongPW.User = url.UserPassword(labRole, labPW+"-wrong")
	cli("rehearse --json wrong lab password", "", "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path, "--lab-dsn", wrongPW.String())
	notLab := "postgres://" + labRole + ":" + labPW + "@198.51.100.7:5432/postgres"
	cli("rehearse --json not a lab", "", "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path, "--lab-dsn", notLab)
	cli("rehearse --json unparsable lab DSN", "", "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path,
		"--lab-dsn", "postgres://"+labRole+":"+labPW+"@127.0.0.1:"+lu.Port()+"/postgres?sslmode=bogus")
	cli("rehearse --json unparsable keyword/value lab DSN", "", "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path,
		"--lab-dsn", "host=127.0.0.1 port="+lu.Port()+" dbname=postgres user="+labRole+" password="+labPW+" sslmode=bogus")
	cli("rehearse --json unparsable lab DSN, password parameter", "", "rehearse", "--json", "--lab-config", cfgPath, "--file", v3Path,
		"--lab-dsn", "postgres://"+labRole+"@127.0.0.1:"+lu.Port()+"/postgres?password="+labPW+"&sslmode=bogus")
	cli("prove --json wrong lab password", "", "prove", "--json", "--out", filepath.Join(dir, "out2"), "--lab-config", cfgPath,
		"--lab-dsn", wrongPW.String(), "--", v3Path)
	badState := "postgres://op:" + badStatePW + "@127.0.0.1:1/state?connect_timeout=2"
	cli("serve unreachable state database", "", "serve", "--addr", "127.0.0.1:0", "--database-url", badState)
	cli("admin unreachable state database", "", "admin", "team", "list", "--database-url", badState)

	// A rehearsal that fails inside the engine (the lab rejects the password):
	// the server logs the error and answers 500.
	badEnv := map[string]string{}
	for k, v := range env {
		badEnv[k] = v
	}
	badEnv[EnvLabDSN] = wrongPW.String()
	badBase, badStop := startServe("serve with a wrong lab password", func(k string) string { return badEnv[k] })
	code, m = call("POST", fmt.Sprintf("/projects/%d/changes", pid), map[string]any{"title": "again",
		"files": []map[string]any{{"kind": "V", "name": "V4__col.sql", "sql": v3, "transactional": true}}}, agentToken)
	if code != 201 {
		t.Fatalf("create change %d %v", code, m)
	}
	cid2 := num(data(m)["id"])
	code, m = callAt(badBase, "POST", fmt.Sprintf("/changes/%d/lint", cid2), map[string]any{"expected_version": num(data(m)["version"])}, agentToken)
	if code != 200 {
		t.Fatalf("lint %d %v", code, m)
	}
	if code, m = callAt(badBase, "POST", fmt.Sprintf("/changes/%d/rehearse", cid2), map[string]any{"expected_version": num(data(m)["version"])}, agentToken); code == 200 {
		t.Fatalf("rehearse with a wrong lab password succeeded: %v", m)
	}
	if !strings.Contains(logs.String(), "password authentication failed") {
		t.Errorf("the failed rehearsal was not logged; logs:\n%s", logs.String())
	}
	badStop()
	stop()

	// What the server stored: connections hold only the sealed DSN and its mask, the audit log no secret.
	st, err := pgx.Connect(ctx, stateDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(ctx)
	for _, table := range []string{"connections", "audit_log", "api_tokens", "sessions", "runs", "proofs", "observations"} {
		var rows string
		if err := st.QueryRow(ctx, "SELECT coalesce(json_agg(t)::text, '') FROM "+pgx.Identifier{table}.Sanitize()+" t").Scan(&rows); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		lk.add("state table "+table, rows)
	}
	lk.add("logs (slog)", logs.String())
	lk.assert(t)
}
