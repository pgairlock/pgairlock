import type { ChangeRequest, ChangeStatus, Proof, Verdict } from "@/schema";
import type { components } from "./openapi.gen";
import type {
  Api,
  Budget,
  ChangeDetail,
  ChangeStep,
  ChangeView,
  Connection,
  ConnectionKind,
  DecisionAction,
  DecisionRequest,
  DecisionResult,
  Environment,
  Project,
  Role,
  Viewer,
} from "./types";

type S = components["schemas"];
type ServerChange = S["ChangeView"];
type Envelope = { ok?: boolean; data?: unknown; error?: { code: string; message: string } | null };

/** A refusal or failure reported by the server's envelope. */
export class ApiError extends Error {
  constructor(
    readonly code: string,
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

/** Console wording for the server's error codes. The server stays the authority; this only explains. */
const messages: Record<string, string> = {
  unauthenticated: "Your session has ended. Sign in again.",
  csrf_failed: "The request was refused because the page lost its session token. Reload the page and try again.",
  not_found: "This change request does not exist or is not visible to you.",
  agent_tokens_cannot_approve: "Agent tokens cannot approve or reject changes.",
  scope_denied: "This action is not allowed for your token.",
  role_required_dba: "Only a DBA of this team can approve or reject.",
  author_cannot_approve: "You authored this change (or own the token that did). Another DBA must approve it.",
  invalid_transition: "This change is not in a state that allows this decision. Reload to see its current status.",
  proof_not_green: "Only a green proof can be approved.",
  exception_not_allowed_for_red: "Exceptions are not allowed for red proofs.",
  reason_required: "A reason is required (at least 20 characters for an exception).",
  environment_not_in_project: "Choose a target environment of this project.",
  from_schema_mismatch: "The source schema changed since this proof was made. Rehearse again.",
  proof_stale: "The proof is stale: the change or its inputs changed. Re-lint and rehearse again.",
  proof_changed: "The proof changed since you loaded it. Review the new proof and decide again.",
  idempotency_key_reused: "This decision was already sent with different content. Reload and try again.",
  engine_unavailable: "The rehearsal engine is not configured on this server.",
  author_or_dba_required: "Only the author or a DBA of this team can do this.",
  connection_in_use: "An approval points at this environment, so it cannot be deleted.",
};

export function refusalMessage(code: string, fallback?: string): string {
  return messages[code] ?? fallback ?? `The server refused the request (${code}).`;
}

const crId = (n: number) => `CR-${n}`;
function crNumber(id: string): number {
  const m = /^CR-(\d+)$/.exec(id);
  if (!m) throw new ApiError("not_found", refusalMessage("not_found"), 404);
  return Number(m[1]);
}

/** Verdict shown in the queue, derived from the status (the proof itself decides on the detail page). */
function verdictOf(status: string): Verdict | null {
  if (status.startsWith("rehearsed_")) return status.slice("rehearsed_".length) as Verdict;
  if (status === "approved") return "green";
  if (status === "approved_with_exception") return "amber";
  return null;
}

const decisionPath: Record<DecisionAction, string> = {
  approve: "approve",
  approve_with_exception: "approve-with-exception",
  reject: "reject",
};

export interface HttpApiOptions {
  /** API origin; "" = same origin (the console is served by `pgairlock serve`). */
  baseUrl?: string;
  fetch?: typeof fetch;
  newIdempotencyKey?: () => string;
}

export interface HttpApi extends Api {
  login(email: string, password: string): Promise<void>;
  logout(): Promise<void>;
}

/** The REST client behind the console's Api interface (cookie session + CSRF header). */
export function createHttpApi(opts: HttpApiOptions = {}): HttpApi {
  const base = opts.baseUrl ?? "";
  const doFetch = opts.fetch ?? ((...a: Parameters<typeof fetch>) => globalThis.fetch(...a));
  const newKey = opts.newIdempotencyKey ?? (() => crypto.randomUUID());
  let csrf: string | null = null;
  /** proof digest → source schema hash recorded with that proof (echoed when approving). */
  const sourceSchema = new Map<string, string>();
  const projectNames = new Map<number, string>();

  async function call<T>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}): Promise<T> {
    const h: Record<string, string> = { Accept: "application/json", ...headers };
    if (body !== undefined) h["Content-Type"] = "application/json";
    if (method !== "GET") {
      if (!csrf && path !== "/sessions") await refreshCsrf();
      if (csrf) h["X-CSRF-Token"] = csrf;
    }
    const res = await doFetch(base + path, {
      method,
      headers: h,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: "same-origin",
    });
    let env: Envelope | null = null;
    try {
      env = (await res.json()) as Envelope;
    } catch {
      throw new ApiError("bad_response", `The server answered ${res.status} without an envelope.`, res.status);
    }
    if (!res.ok || !env?.ok) {
      const code = env?.error?.code ?? "request_failed";
      throw new ApiError(code, refusalMessage(code, env?.error?.message), res.status);
    }
    return env.data as T;
  }

  const toProject = (p: S["ProjectView"]): Project => ({ id: String(p.id), name: p.name, team_id: String(p.team_id) });
  const toConnection = (c: S["ConnectionView"]): Connection => ({
    id: String(c.id),
    env: c.env,
    kind: c.kind as ConnectionKind,
    dsn_masked: c.dsn,
    ...(c.system_identifier ? { system_identifier: c.system_identifier } : {}),
  });
  const toBudgets = (m: Record<string, number> | null): Budget[] =>
    Object.entries(m ?? {})
      .map(([invariant, budget_ms]) => ({ invariant, budget_ms }))
      .sort((a, b) => a.invariant.localeCompare(b.invariant));
  const toStep = (c: ServerChange): ChangeStep => ({
    id: crId(c.id),
    status: c.status as ChangeStatus,
    version: c.version,
    findings: (c.findings ?? []).map((f) => ({ rule: f.rule, statement: f.statement, message: f.message })),
  });
  const projectPath = (id: string) => `/projects/${Number(id)}`;

  async function refreshCsrf() {
    const me = await call<S["MeData"]>("GET", "/me");
    csrf = me.csrf_token ?? null;
    return me;
  }

  function toView(c: ServerChange, project: string, teamId: number | null, files: ChangeRequest["files"]): ChangeView {
    const author: ChangeRequest["author"] =
      c.author_token != null ? { kind: "token", id: `token-${c.author_token}` } : { kind: "user", id: `user-${c.author_user ?? c.author_owner}` };
    const request: ChangeRequest = {
      schema: "pgairlock.change-request/v1",
      id: crId(c.id),
      project,
      title: c.title,
      ...(c.intent ? { intent: c.intent } : {}),
      author,
      status: c.status as ChangeStatus,
      files,
      ...(c.manifest_sha ? { manifest_sha: c.manifest_sha } : {}),
      ...(c.proof_digest ? { proof_digest: c.proof_digest } : {}),
    };
    return {
      request,
      team: teamId == null ? "—" : `team ${teamId}`,
      team_id: teamId == null ? "" : String(teamId),
      project_id: String(c.project_id),
      author_owner: String(c.author_owner),
      author_label: c.author_token != null ? `agent token #${c.author_token} (owner: user #${c.author_owner})` : `user #${c.author_owner}`,
      updated_at: c.updated_at,
      verdict: verdictOf(c.status),
      version: c.version,
    };
  }

  return {
    async login(email, password) {
      try {
        const d = await call<S["LoginData"]>("POST", "/sessions", { email, password });
        csrf = d.csrf_token;
      } catch (e) {
        if (e instanceof ApiError && e.code === "unauthenticated") {
          throw new ApiError(e.code, "Wrong email or password, or the account is disabled.", e.status);
        }
        throw e;
      }
    },

    async logout() {
      try {
        await call("DELETE", "/sessions/current");
      } finally {
        csrf = null;
      }
    },

    async me(): Promise<Viewer> {
      const me = await refreshCsrf();
      const roles: Record<string, Role> = {};
      for (const [team, role] of Object.entries(me.roles ?? {})) roles[team] = role === "dba" ? "dba" : "developer";
      return {
        user_id: String(me.user_id),
        name: me.kind === "token" ? `token for user #${me.user_id}` : `user #${me.user_id}`,
        role: Object.values(roles).includes("dba") ? "dba" : "developer",
        kind: me.kind === "token" && me.scope === "agent:propose" ? "agent_token" : "session",
        roles,
      };
    },

    async listChanges() {
      const projects = await call<S["ProjectView"][]>("GET", "/projects");
      const lists = await Promise.all(
        projects.map(async (p) => {
          projectNames.set(p.id, p.name);
          const cs = (await call<ServerChange[] | null>("GET", `/projects/${p.id}/changes`)) ?? [];
          return cs.map((c) => toView(c, p.name, p.team_id, [] as unknown as ChangeRequest["files"])); // files load with the detail
        }),
      );
      return lists.flat().sort((a, b) => b.updated_at.localeCompare(a.updated_at));
    },

    async getChange(id): Promise<ChangeDetail> {
      const n = crNumber(id);
      const c = await call<ServerChange>("GET", `/changes/${n}`);
      const [files, proofView, project, envs] = await Promise.all([
        call<S["FileView"][] | null>("GET", `/changes/${n}/files`),
        call<S["ProofView"]>("GET", `/changes/${n}/proof`).catch((e: unknown) => {
          if (e instanceof ApiError && e.code === "invalid_input") return null; // no proof yet
          throw e;
        }),
        call<S["ProjectView"]>("GET", `/projects/${c.project_id}`),
        call<S["ConnectionView"][] | null>("GET", `/projects/${c.project_id}/connections`).catch((e: unknown) => {
          if (e instanceof ApiError && (e.status === 403 || e.status === 404)) return []; // not allowed to list environments
          throw e;
        }),
      ]);
      projectNames.set(project.id, project.name);
      const proof = (proofView?.proof ?? null) as Proof | null;
      if (proof && proofView) sourceSchema.set(proof.proof_digest, proofView.source_schema_sha);
      const view = toView(
        c,
        project.name,
        project.team_id,
        (files ?? []).map((f) => ({ name: f.name, role: f.kind === "U" ? "undo" : "forward", transactional: f.transactional, sha: f.sha, sql: f.sql })) as ChangeRequest["files"],
      );
      const environments: Environment[] = (envs ?? [])
        .filter((e) => e.kind === "lab_target" || e.kind === "other")
        .map((e) => ({ id: String(e.id), name: e.env, kind: e.kind as Environment["kind"] }));
      return { ...view, verdict: proof?.verdict ?? null, proof, environments };
    },

    async decide(req: DecisionRequest): Promise<DecisionResult> {
      const n = crNumber(req.change_id);
      const body: Record<string, unknown> = { expected_version: req.expected_version };
      if (req.action !== "reject") {
        const from = sourceSchema.get(req.proof_digest);
        if (!from) {
          // The snapshot is not the proof this client loaded: never send a decision on evidence it did not show.
          return { ok: false, error: { code: "proof_changed", message: refusalMessage("proof_changed") } };
        }
        Object.assign(body, {
          proof_digest: req.proof_digest,
          manifest_sha: req.manifest_sha,
          environment_id: Number(req.environment_id),
          expected_from_schema_sha: from,
        });
      }
      if (req.reason) body.reason = req.reason;
      try {
        const d = await call<S["DecisionView"]>("POST", `/changes/${n}/${decisionPath[req.action]}`, body, { "Idempotency-Key": newKey() });
        return { ok: true, status: d.status as ChangeStatus };
      } catch (e) {
        if (e instanceof ApiError) return { ok: false, error: { code: e.code, message: e.message } };
        throw e;
      }
    },

    async listProjects() {
      return ((await call<S["ProjectView"][] | null>("GET", "/projects")) ?? []).map(toProject);
    },

    async getProject(id) {
      return toProject(await call<S["ProjectView"]>("GET", projectPath(id)));
    },

    async listProjectChanges(projectId) {
      const p = await call<S["ProjectView"]>("GET", projectPath(projectId));
      const cs = (await call<ServerChange[] | null>("GET", `${projectPath(projectId)}/changes`)) ?? [];
      return cs
        .map((c) => toView(c, p.name, p.team_id, [] as unknown as ChangeRequest["files"]))
        .sort((a, b) => b.updated_at.localeCompare(a.updated_at));
    },

    async listConnections(projectId) {
      return ((await call<S["ConnectionView"][] | null>("GET", `${projectPath(projectId)}/connections`)) ?? []).map(toConnection);
    },

    async createConnection(projectId, input) {
      return toConnection(await call<S["ConnectionView"]>("POST", `${projectPath(projectId)}/connections`, input));
    },

    async listBudgets(projectId) {
      return toBudgets(await call<Record<string, number> | null>("GET", `${projectPath(projectId)}/budgets`));
    },

    async setBudget(projectId, invariant, budgetMs) {
      const path = `${projectPath(projectId)}/budgets/${encodeURIComponent(invariant)}`;
      return toBudgets(await call<Record<string, number> | null>("PUT", path, { budget_ms: budgetMs }));
    },

    async createChange(projectId, input) {
      return toStep(await call<ServerChange>("POST", `${projectPath(projectId)}/changes`, input));
    },

    async editChange(id, expectedVersion, files) {
      return toStep(await call<ServerChange>("PUT", `/changes/${crNumber(id)}/files`, { expected_version: expectedVersion, files }));
    },

    async lint(id, expectedVersion) {
      return toStep(await call<ServerChange>("POST", `/changes/${crNumber(id)}/lint`, { expected_version: expectedVersion }));
    },

    async updateChange(id, expectedVersion, meta) {
      return toStep(await call<ServerChange>("PATCH", `/changes/${crNumber(id)}`, { expected_version: expectedVersion, ...meta }));
    },

    async deleteChange(id, expectedVersion) {
      await call("DELETE", `/changes/${crNumber(id)}?expected_version=${expectedVersion}`);
    },

    async updateConnection(id, patch) {
      const c = await call<S["ConnectionUpdateView"]>("PATCH", `/connections/${Number(id)}`, patch);
      return { ...toConnection(c), revoked_approvals: c.revoked_approvals };
    },

    async deleteConnection(id) {
      await call("DELETE", `/connections/${Number(id)}`);
    },

    async deleteBudget(projectId, invariant) {
      return toBudgets(await call<Record<string, number> | null>("DELETE", `${projectPath(projectId)}/budgets/${encodeURIComponent(invariant)}`));
    },

    async rehearse(id, expectedVersion) {
      return toStep(await call<ServerChange>("POST", `/changes/${crNumber(id)}/rehearse`, { expected_version: expectedVersion }));
    },
  };
}
