import { ApiError, createHttpApi, refusalMessage } from "./http";
import green from "@/fixtures/proof-green.json";

type Call = { method: string; path: string; headers: Record<string, string>; body: unknown };
type Reply = { status?: number; data?: unknown; error?: { code: string; message: string } };

/** A fake server: routes "METHOD /path" to an envelope reply, and records every call. */
function fakeServer(routes: Record<string, Reply | ((c: Call) => Reply)>) {
  const calls: Call[] = [];
  const fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://console.test");
    const headers = Object.fromEntries(new Headers(init?.headers).entries());
    const call: Call = { method: init?.method ?? "GET", path: url.pathname, headers, body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    const route = routes[`${call.method} ${call.path}`];
    const r = typeof route === "function" ? route(call) : route;
    if (!r) return new Response(JSON.stringify({ ok: false, data: null, error: { code: "not_found", message: "not found" } }), { status: 404 });
    const ok = !r.error;
    return new Response(JSON.stringify({ ok, data: ok ? (r.data ?? null) : null, error: r.error ?? null, recovery: [], hints: [], diagnostics: { request_id: "r", duration_ms: 1 } }), {
      status: r.status ?? (ok ? 200 : 400),
      headers: { "Content-Type": "application/json" },
    });
  });
  return { fetch, calls };
}

const change = {
  id: 7, project_id: 3, title: "index", status: "rehearsed_green", version: 4, manifest_sha: green.manifest_sha,
  proof_digest: green.proof_digest, author_user: 11, author_owner: 11, updated_at: "2026-11-28T12:00:00Z",
};
const detailRoutes: Record<string, Reply> = {
  "GET /changes/7": { data: change },
  "GET /changes/7/files": { data: [{ kind: "V", name: "V2__idx.sql", sql: "CREATE INDEX …", transactional: false, sha: "sha256:" + "a".repeat(64) }] },
  "GET /changes/7/proof": { data: { proof: green, source_schema_sha: "sha256:" + "b".repeat(64) } },
  "GET /projects/3": { data: { id: 3, team_id: 1, name: "orders", inputs_rev: 2 } },
  "GET /projects/3/connections": {
    data: [
      { id: 5, env: "staging", kind: "lab_target", dsn: "postgres://app:***@db/x" },
      { id: 6, env: "golden", kind: "lab_golden", dsn: "postgres://app:***@db/g" },
    ],
  },
  "GET /me": { data: { user_id: 12, kind: "session", roles: { "1": "dba" }, csrf_token: "csrf-from-me" } },
};

describe("http api client", () => {
  it("logs in, keeps the CSRF token and sends it only on unsafe requests", async () => {
    const s = fakeServer({ ...detailRoutes, "POST /sessions": { data: { csrf_token: "csrf-1", expires_at: "x" } }, "POST /changes/7/approve": { data: { change_id: 7, status: "approved", version: 5, approval_id: 1 } } });
    const api = createHttpApi({ fetch: s.fetch });
    await api.login("dba@a.test", "pw");
    expect(s.calls[0]).toMatchObject({ method: "POST", path: "/sessions", body: { email: "dba@a.test", password: "pw" } });
    await api.getChange("CR-7");
    expect(s.calls.filter((c) => c.method === "GET").every((c) => !("x-csrf-token" in c.headers))).toBe(true);
    await api.decide({ action: "approve", change_id: "CR-7", proof_digest: green.proof_digest, manifest_sha: green.manifest_sha, environment_id: "5", expected_version: 4 });
    const post = s.calls.find((c) => c.path === "/changes/7/approve")!;
    expect(post.headers["x-csrf-token"]).toBe("csrf-1");
    expect(s.fetch.mock.calls.every(([, init]) => init?.credentials === "same-origin")).toBe(true);
  });

  it("reports a failed sign-in as wrong credentials, not as an ended session", async () => {
    const s = fakeServer({ "POST /sessions": { status: 401, error: { code: "unauthenticated", message: "authentication required" } } });
    const err = await createHttpApi({ fetch: s.fetch }).login("a@b.test", "nope").catch((e: unknown) => e);
    expect(err).toMatchObject({ code: "unauthenticated", message: "Wrong email or password, or the account is disabled." });
  });

  it("recovers the CSRF token from /me after a reload before an unsafe request", async () => {
    const s = fakeServer({ ...detailRoutes, "POST /changes/7/reject": { data: { change_id: 7, status: "rejected", version: 5 } } });
    const api = createHttpApi({ fetch: s.fetch });
    await api.getChange("CR-7");
    await api.decide({ action: "reject", change_id: "CR-7", proof_digest: green.proof_digest, manifest_sha: green.manifest_sha, reason: "no", expected_version: 4 });
    expect(s.calls.find((c) => c.path === "/changes/7/reject")!.headers["x-csrf-token"]).toBe("csrf-from-me");
  });

  it("decodes the envelope and raises ApiError with the server code", async () => {
    const s = fakeServer({ "GET /me": { status: 401, error: { code: "unauthenticated", message: "authentication required" } } });
    const api = createHttpApi({ fetch: s.fetch });
    const err = await api.me().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ code: "unauthenticated", status: 401 });
  });

  it("maps the principal: DBA role in any team, agent tokens", async () => {
    const dba = createHttpApi({ fetch: fakeServer(detailRoutes).fetch });
    expect(await dba.me()).toMatchObject({ user_id: "12", role: "dba", kind: "session" });
    const agent = createHttpApi({
      fetch: fakeServer({ "GET /me": { data: { user_id: 12, kind: "token", scope: "agent:propose", roles: { "1": "dba" } } } }).fetch,
    });
    expect(await agent.me()).toMatchObject({ kind: "agent_token" });
  });

  it("builds the change detail: files, proof, target environments only", async () => {
    const api = createHttpApi({ fetch: fakeServer(detailRoutes).fetch });
    const d = await api.getChange("CR-7");
    expect(d.request).toMatchObject({ id: "CR-7", project: "orders", status: "rehearsed_green", proof_digest: green.proof_digest });
    expect(d.request.files[0]).toMatchObject({ name: "V2__idx.sql", role: "forward", transactional: false });
    expect(d.author_owner).toBe("11");
    expect(d.version).toBe(4);
    expect(d.proof?.proof_digest).toBe(green.proof_digest);
    expect(d.verdict).toBe("green");
    expect(d.environments).toEqual([{ id: "5", name: "staging", kind: "lab_target" }]);
  });

  it("shows no proof yet and no environments when the caller may not list them", async () => {
    const api = createHttpApi({
      fetch: fakeServer({
        ...detailRoutes,
        "GET /changes/7": { data: { ...change, status: "linted", proof_digest: undefined, manifest_sha: undefined } },
        "GET /changes/7/proof": { status: 422, error: { code: "invalid_input", message: "this change has no proof yet; rehearse it first" } },
        "GET /projects/3/connections": { status: 403, error: { code: "scope_denied", message: "scope denied" } },
      }).fetch,
    });
    const d = await api.getChange("CR-7");
    expect(d.proof).toBeNull();
    expect(d.verdict).toBeNull();
    expect(d.environments).toEqual([]);
  });

  it("sends the decision snapshot with the proof's source schema hash and a fresh idempotency key", async () => {
    const s = fakeServer({ ...detailRoutes, "POST /changes/7/approve": { data: { change_id: 7, status: "approved", version: 5, approval_id: 1 } } });
    const keys = ["k1", "k2"];
    const api = createHttpApi({ fetch: s.fetch, newIdempotencyKey: () => keys.shift()! });
    await api.getChange("CR-7");
    const req = { action: "approve" as const, change_id: "CR-7", proof_digest: green.proof_digest, manifest_sha: green.manifest_sha, environment_id: "5", expected_version: 4 };
    expect(await api.decide(req)).toEqual({ ok: true, status: "approved" });
    await api.decide(req);
    const posts = s.calls.filter((c) => c.path === "/changes/7/approve");
    expect(posts[0]!.body).toEqual({
      proof_digest: green.proof_digest, manifest_sha: green.manifest_sha, environment_id: 5,
      expected_from_schema_sha: "sha256:" + "b".repeat(64), expected_version: 4,
    });
    expect(posts.map((p) => p.headers["idempotency-key"])).toEqual(["k1", "k2"]);
  });

  it("refuses locally when the snapshot's proof is not the proof it loaded", async () => {
    const s = fakeServer(detailRoutes);
    const api = createHttpApi({ fetch: s.fetch });
    await api.getChange("CR-7");
    const res = await api.decide({ action: "approve", change_id: "CR-7", proof_digest: "sha256:" + "f".repeat(64), manifest_sha: green.manifest_sha, environment_id: "5", expected_version: 4 });
    expect(res).toMatchObject({ ok: false, error: { code: "proof_changed" } });
    expect(s.calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("maps server refusal codes to the console's messages", async () => {
    const s = fakeServer({ ...detailRoutes, "POST /changes/7/approve-with-exception": { status: 409, error: { code: "exception_not_allowed_for_red", message: "exception not allowed for red" } } });
    const api = createHttpApi({ fetch: s.fetch });
    await api.getChange("CR-7");
    const res = await api.decide({ action: "approve_with_exception", change_id: "CR-7", proof_digest: green.proof_digest, manifest_sha: green.manifest_sha, environment_id: "5", reason: "x".repeat(25), expected_version: 4 });
    expect(res).toEqual({ ok: false, error: { code: "exception_not_allowed_for_red", message: refusalMessage("exception_not_allowed_for_red") } });
    for (const code of ["proof_changed", "proof_stale", "proof_not_green", "invalid_transition", "author_cannot_approve", "role_required_dba",
      "agent_tokens_cannot_approve", "reason_required", "environment_not_in_project", "from_schema_mismatch", "idempotency_key_reused", "csrf_failed"]) {
      expect(refusalMessage(code)).not.toMatch(/_/);
    }
    expect(refusalMessage("something_new", "server text")).toBe("server text");
  });

  it("lists changes across the caller's projects, newest first", async () => {
    const s = fakeServer({
      "GET /projects": { data: [{ id: 3, team_id: 1, name: "orders" }, { id: 4, team_id: 1, name: "billing" }] },
      "GET /projects/3/changes": { data: [{ ...change, updated_at: "2026-11-28T10:00:00Z" }] },
      "GET /projects/4/changes": { data: [{ ...change, id: 8, project_id: 4, status: "approved", updated_at: "2026-11-28T11:00:00Z" }] },
    });
    const list = await createHttpApi({ fetch: s.fetch }).listChanges();
    expect(list.map((c) => [c.request.id, c.request.project, c.verdict])).toEqual([["CR-8", "billing", "green"], ["CR-7", "orders", "green"]]);
  });
});

describe("http api client: project CRUD", () => {
  const me = { "GET /me": { data: { user_id: 12, kind: "session", roles: { "1": "dba", "2": "developer" }, csrf_token: "c" } } };

  it("reads the viewer's role per team", async () => {
    const v = await createHttpApi({ fetch: fakeServer(me).fetch }).me();
    expect(v.roles).toEqual({ "1": "dba", "2": "developer" });
    expect(v.role).toBe("dba");
  });

  it("creates a change with forward and undo files, then lints and rehearses with the version it got", async () => {
    const s = fakeServer({
      ...me,
      "POST /projects/3/changes": { status: 201, data: { ...change, status: "draft", version: 1 } },
      "POST /changes/7/lint": { data: { ...change, status: "linted", version: 2, findings: [{ rule: "PGA001", statement: 1, message: "m" }] } },
      "POST /changes/7/rehearse": { data: { ...change, status: "rehearsed_green", version: 3 } },
    });
    const api = createHttpApi({ fetch: s.fetch });
    const files = [
      { kind: "V" as const, name: "V2__idx.sql", sql: "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON t (c);", transactional: false },
      { kind: "U" as const, name: "U2__idx.sql", sql: "DROP INDEX i;", transactional: true },
    ];
    const created = await api.createChange("3", { title: "index", files });
    expect(created).toEqual({ id: "CR-7", status: "draft", version: 1, findings: [] });
    expect(s.calls.find((c) => c.path === "/projects/3/changes")!.body).toEqual({ title: "index", files });
    const linted = await api.lint("CR-7", 1);
    expect(linted.findings).toEqual([{ rule: "PGA001", statement: 1, message: "m" }]);
    expect(s.calls.find((c) => c.path === "/changes/7/lint")!.body).toEqual({ expected_version: 1 });
    expect((await api.rehearse("CR-7", 2)).status).toBe("rehearsed_green");
    expect(s.calls.filter((c) => c.method === "POST").every((c) => c.headers["x-csrf-token"] === "c")).toBe(true);
  });

  it("edits files with the expected version", async () => {
    const s = fakeServer({ ...me, "PUT /changes/7/files": { data: { ...change, status: "draft", version: 5 } } });
    const step = await createHttpApi({ fetch: s.fetch }).editChange("CR-7", 4, [{ kind: "V", name: "V2.sql", sql: "SELECT 2;", transactional: true }]);
    expect(step.version).toBe(5);
    expect(s.calls.at(-1)!.body).toEqual({ expected_version: 4, files: [{ kind: "V", name: "V2.sql", sql: "SELECT 2;", transactional: true }] });
  });

  it("lists connections masked and creates one without echoing the secret", async () => {
    const s = fakeServer({
      ...me,
      "GET /projects/3/connections": { data: [{ id: 5, env: "staging", kind: "lab_target", dsn: "postgres://app:***@db/x" }] },
      "POST /projects/3/connections": { status: 201, data: { id: 6, env: "prod", kind: "other", dsn: "postgres://app:***@db/p" } },
    });
    const api = createHttpApi({ fetch: s.fetch });
    expect(await api.listConnections("3")).toEqual([{ id: "5", env: "staging", kind: "lab_target", dsn_masked: "postgres://app:***@db/x" }]);
    const c = await api.createConnection("3", { env: "prod", kind: "other", dsn: "postgres://app:pw@db/p" });
    expect(c.dsn_masked).toBe("postgres://app:***@db/p");
    expect(s.calls.at(-1)!.body).toEqual({ env: "prod", kind: "other", dsn: "postgres://app:pw@db/p" });
  });

  it("lists and sets budgets", async () => {
    const s = fakeServer({
      ...me,
      "GET /projects/3/budgets": { data: { "write_stall_budget.public.b": 200, "read_stall_budget.public.a": 100 } },
      "PUT /projects/3/budgets/write_stall_budget.public.b": { data: { "write_stall_budget.public.b": 500 } },
    });
    const api = createHttpApi({ fetch: s.fetch });
    expect(await api.listBudgets("3")).toEqual([
      { invariant: "read_stall_budget.public.a", budget_ms: 100 },
      { invariant: "write_stall_budget.public.b", budget_ms: 200 },
    ]);
    expect(await api.setBudget("3", "write_stall_budget.public.b", 500)).toEqual([{ invariant: "write_stall_budget.public.b", budget_ms: 500 }]);
    expect(s.calls.at(-1)).toMatchObject({ method: "PUT", body: { budget_ms: 500 } });
  });

  it("updates title and intent, deletes a draft, updates and deletes a connection, deletes a budget", async () => {
    const s = fakeServer({
      ...me,
      "PATCH /changes/7": { data: { ...change, status: "draft", version: 2, title: "t2", intent: "why" } },
      "DELETE /changes/7": { data: {} },
      "PATCH /connections/5": { data: { id: 5, env: "prod", kind: "other", dsn: "postgres://app:***@db/p", revoked_approvals: 2 } },
      "DELETE /connections/5": { data: {} },
      "DELETE /projects/3/budgets/write_stall_budget.public.b": { data: { "read_stall_budget.public.a": 100 } },
    });
    const api = createHttpApi({ fetch: s.fetch });
    expect(await api.updateChange("CR-7", 1, { title: "t2", intent: "why" })).toMatchObject({ id: "CR-7", version: 2 });
    expect(s.calls.at(-1)).toMatchObject({ method: "PATCH", body: { expected_version: 1, title: "t2", intent: "why" } });
    await api.deleteChange("CR-7", 2);
    const del = s.fetch.mock.calls.at(-1)![0];
    expect(String(del)).toBe("/changes/7?expected_version=2");
    expect(await api.updateConnection("5", { env: "prod", dsn: "postgres://app:pw@db/p" })).toMatchObject({ dsn_masked: "postgres://app:***@db/p", revoked_approvals: 2 });
    expect(s.calls.at(-1)!.body).toEqual({ env: "prod", dsn: "postgres://app:pw@db/p" });
    await api.deleteConnection("5");
    expect(await api.deleteBudget("3", "write_stall_budget.public.b")).toEqual([{ invariant: "read_stall_budget.public.a", budget_ms: 100 }]);
    expect(s.calls.filter((c) => c.method !== "GET").every((c) => c.headers["x-csrf-token"] === "c")).toBe(true);
    expect(refusalMessage("author_or_dba_required")).toBe("Only the author or a DBA of this team can do this.");
    expect(refusalMessage("connection_in_use")).toBe("An approval points at this environment, so it cannot be deleted.");
  });

  it("lists projects and a project's changes", async () => {
    const s = fakeServer({
      ...me,
      "GET /projects": { data: [{ id: 3, team_id: 1, name: "orders", inputs_rev: 0 }] },
      "GET /projects/3": { data: { id: 3, team_id: 1, name: "orders", inputs_rev: 0 } },
      "GET /projects/3/changes": { data: [change] },
    });
    const api = createHttpApi({ fetch: s.fetch });
    expect(await api.listProjects()).toEqual([{ id: "3", name: "orders", team_id: "1" }]);
    const cs = await api.listProjectChanges("3");
    expect(cs.map((c) => [c.request.id, c.project_id, c.team_id])).toEqual([["CR-7", "3", "1"]]);
  });
});
