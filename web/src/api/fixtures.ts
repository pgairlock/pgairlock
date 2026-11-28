import type { ChangeRequest, Proof } from "@/schema";
import red from "@/fixtures/proof-red.json";
import amber from "@/fixtures/proof-amber.json";
import green from "@/fixtures/proof-green.json";
import { EXCEPTION_REASON_MIN } from "@/lib/decision";
import { ApiError, refusalMessage } from "./http";
import type {
  Api,
  ChangeDetail,
  ChangeFileInput,
  ChangeStep,
  Connection,
  DecisionAction,
  DecisionRequest,
  DecisionResult,
  Environment,
  LintFinding,
  Project,
  Viewer,
} from "./types";

// Fixture proofs are the schema examples (validated by the Go schema tests). JSON imports widen
// literal types, so they are cast once here.
const proofs: Record<string, Proof> = {
  "CR-1": red as unknown as Proof,
  "CR-2": amber as unknown as Proof,
  "CR-3": green as unknown as Proof,
};

export const fixtureViewers = {
  dba: { user_id: "u-dba-1", name: "Dana (DBA)", role: "dba", kind: "session" },
  "dba-author": { user_id: "u-dba-2", name: "Bo (DBA, author of CR-2)", role: "dba", kind: "session" },
  developer: { user_id: "u-dev-1", name: "Ade (developer)", role: "developer", kind: "session" },
} as const satisfies Record<string, Viewer>;
export type FixtureViewerKey = keyof typeof fixtureViewers;

const environments: Environment[] = [
  { id: "env-lab-target", name: "lab target (127.0.0.1:55432)", kind: "lab_target" },
];

function request(id: string, title: string, author: ChangeRequest["author"], proof: Proof): ChangeRequest {
  return {
    schema: "pgairlock.change-request/v1",
    id,
    project: "orders-service",
    title,
    author,
    status: `rehearsed_${proof.verdict}`,
    files: proof.change.files.map((f) => ({ name: f.name, role: "forward", transactional: f.transactional, sha: f.sha })) as ChangeRequest["files"],
    manifest_sha: proof.manifest_sha,
    proof_digest: proof.proof_digest,
  };
}

function seed(): ChangeDetail[] {
  const p1 = proofs["CR-1"]!, p2 = proofs["CR-2"]!, p3 = proofs["CR-3"]!;
  return [
    {
      request: request("CR-1", "Index customer_interactions.customer_id", { kind: "user", id: "u-dev-1" }, p1),
      team: "payments", team_id: "team-payments", project_id: "1", author_owner: "u-dev-1", author_label: "Ade (developer)",
      updated_at: "2026-11-28T10:02:00Z", verdict: p1.verdict, version: 3, proof: p1, environments,
    },
    {
      request: request("CR-2", "Add orders.note", { kind: "user", id: "u-dba-2" }, p2),
      team: "payments", team_id: "team-payments", project_id: "1", author_owner: "u-dba-2", author_label: "Bo (DBA)",
      updated_at: "2026-11-28T11:02:00Z", verdict: p2.verdict, version: 3, proof: p2, environments,
    },
    {
      request: request("CR-3", "Index customer_interactions.customer_id concurrently", { kind: "token", id: "tok_agent_1" }, p3),
      team: "payments", team_id: "team-payments", project_id: "1", author_owner: "u-dev-1", author_label: "agent token tok_agent_1 (owner: Ade)",
      updated_at: "2026-11-28T12:02:00Z", verdict: p3.verdict, version: 3, proof: p3, environments,
    },
  ];
}

const project: Project = { id: "1", name: "orders-service", team_id: "team-payments" };

/** Same masking as the server (store.MaskDSN): the password becomes ***. */
export function maskDSN(dsn: string): string {
  try {
    const u = new URL(dsn);
    if (u.password) u.password = "***";
    if (u.searchParams.has("password")) u.searchParams.set("password", "***");
    return u.toString().replace(/%2A%2A%2A/g, "***");
  } catch {
    return dsn.replace(/(password=)\S+/g, "$1***");
  }
}

function refuse(code: string): never {
  throw new ApiError(code, refusalMessage(code), code === "not_found" ? 404 : code === "invalid_transition" ? 409 : 403);
}

/** In-memory Api over the schema example proofs. Decisions and edits change only this memory. */
export function createFixtureApi(viewerKey: FixtureViewerKey = "dba"): Api {
  const changes = seed();
  const viewer: Viewer = fixtureViewers[viewerKey];
  const find = (id: string) => changes.find((c) => c.request.id === id);
  const connections: Connection[] = [
    { id: "env-lab-target", env: "lab target (127.0.0.1:55432)", kind: "lab_target", dsn_masked: "postgres://postgres:***@127.0.0.1:55432/postgres" },
  ];
  const budgets = new Map<string, number>([["write_stall_budget.public.customer_interactions", 200]]);
  const files = new Map<string, ChangeFileInput[]>();
  /** change id → environment its live approval is bound to. */
  const approvedOn = new Map<string, string>();
  let next = changes.length + 1;
  const isDba = () => viewer.kind === "session" && viewer.role === "dba";
  const listBudgets = () => [...budgets].map(([invariant, budget_ms]) => ({ invariant, budget_ms })).sort((a, b) => a.invariant.localeCompare(b.invariant));
  const step = (c: ChangeDetail, findings: LintFinding[] = []): ChangeStep => ({ id: c.request.id, status: c.request.status, version: c.version, findings });
  /** A manifest input changed: proofs and approvals of the project become stale (approval spec R04). */
  const staleAll = () => {
    for (const c of changes) {
      if (c.request.status.startsWith("rehearsed_") || c.request.status.startsWith("approved")) {
        c.request.status = "stale";
        c.version += 1;
      }
    }
  };
  const casLoad = (id: string, expectedVersion: number) => {
    const c = find(id) ?? refuse("not_found");
    if (c.version !== expectedVersion) refuse("proof_changed");
    return c;
  };
  const toRequestFiles = (fs: ChangeFileInput[]) =>
    fs.map((f) => ({ name: f.name, role: f.kind === "U" ? "undo" : "forward", transactional: f.transactional, sha: "sha256:" + "0".repeat(64), sql: f.sql })) as ChangeRequest["files"];
  return {
    async login() {},
    async logout() {},
    async me() {
      return viewer;
    },
    async listChanges() {
      return changes.map(({ proof: _p, environments: _e, ...view }) => view);
    },
    async getChange(id) {
      const c = find(id);
      if (!c) throw new Error(`not_found: ${id}`);
      return structuredClone(c);
    },
    async decide(req: DecisionRequest): Promise<DecisionResult> {
      const res = decideFixture(viewer, find(req.change_id), req);
      if (res.ok && req.action !== "reject" && req.environment_id) approvedOn.set(req.change_id, req.environment_id);
      return res;
    },
    async listProjects() {
      return [project];
    },
    async getProject(id) {
      return id === project.id ? project : refuse("not_found");
    },
    async listProjectChanges(id) {
      if (id !== project.id) refuse("not_found");
      return changes.map(({ proof: _p, environments: _e, ...view }) => structuredClone(view));
    },
    async listConnections() {
      return structuredClone(connections);
    },
    async createConnection(_id, input) {
      if (!isDba()) refuse("role_required_dba");
      const c: Connection = { id: `env-${connections.length + 1}`, env: input.env, kind: input.kind, dsn_masked: maskDSN(input.dsn) };
      connections.push(c);
      return c;
    },
    async listBudgets() {
      return listBudgets();
    },
    async setBudget(_id, invariant, ms) {
      if (!isDba()) refuse("role_required_dba");
      budgets.set(invariant, ms);
      staleAll();
      return listBudgets();
    },
    async createChange(_id, input) {
      const id = `CR-${next++}`;
      const c: ChangeDetail = {
        request: { schema: "pgairlock.change-request/v1", id, project: project.name, title: input.title, ...(input.intent ? { intent: input.intent } : {}), author: { kind: "user", id: viewer.user_id }, status: "draft", files: toRequestFiles(input.files) },
        team: "payments", team_id: project.team_id, project_id: project.id, author_owner: viewer.user_id, author_label: viewer.name,
        updated_at: new Date().toISOString(), verdict: null, version: 1, proof: null, environments,
      };
      changes.unshift(c);
      files.set(id, input.files);
      return step(c);
    },
    async editChange(id, expectedVersion, fs) {
      const c = casLoad(id, expectedVersion);
      if (c.request.status !== "draft" && c.request.status !== "linted") refuse("invalid_transition");
      c.request.files = toRequestFiles(fs);
      c.request.status = "draft";
      c.version += 1;
      files.set(id, fs);
      return step(c);
    },
    async lint(id, expectedVersion) {
      const c = casLoad(id, expectedVersion);
      if (c.request.status !== "draft" && c.request.status !== "stale") refuse("invalid_transition");
      const findings: LintFinding[] = (files.get(id) ?? []).some((f) => /CREATE INDEX /i.test(f.sql) && !/CONCURRENTLY/i.test(f.sql))
        ? [{ rule: "PGA001", statement: 1, message: "CREATE INDEX without CONCURRENTLY blocks writes" }]
        : [];
      c.request.status = "linted";
      c.version += 1;
      return step(c, findings);
    },
    async updateChange(id, expectedVersion, meta) {
      const c = casLoad(id, expectedVersion);
      if ((c.request.status !== "draft" && c.request.status !== "linted") || c.request.proof_digest) refuse("invalid_transition");
      if (viewer.user_id !== c.author_owner && !isDba()) refuse("author_or_dba_required");
      if (meta.title !== undefined) c.request.title = meta.title;
      if (meta.intent !== undefined) c.request.intent = meta.intent;
      c.version += 1;
      return step(c);
    },
    async deleteChange(id, expectedVersion) {
      const c = casLoad(id, expectedVersion);
      if ((c.request.status !== "draft" && c.request.status !== "linted") || c.request.proof_digest) refuse("invalid_transition");
      if (viewer.user_id !== c.author_owner && !isDba()) refuse("author_or_dba_required");
      changes.splice(changes.indexOf(c), 1);
    },
    async updateConnection(id, patch) {
      if (!isDba()) refuse("role_required_dba");
      const c = connections.find((x) => x.id === id) ?? refuse("not_found");
      if (patch.env !== undefined) c.env = patch.env;
      if (patch.dsn !== undefined) c.dsn_masked = maskDSN(patch.dsn);
      if (patch.system_identifier !== undefined) c.system_identifier = patch.system_identifier || undefined;
      let revoked = 0;
      if (patch.dsn !== undefined) {
        // A new DSN revokes the live approvals bound to this environment (the change goes stale).
        for (const [changeId, envId] of [...approvedOn]) {
          const ch = find(changeId);
          if (envId !== id || !ch || !ch.request.status.startsWith("approved")) continue;
          ch.request.status = "stale";
          ch.version += 1;
          approvedOn.delete(changeId);
          revoked++;
        }
      }
      return { ...structuredClone(c), revoked_approvals: revoked };
    },
    async deleteConnection(id) {
      if (!isDba()) refuse("role_required_dba");
      const i = connections.findIndex((x) => x.id === id);
      if (i < 0) refuse("not_found");
      connections.splice(i, 1);
    },
    async deleteBudget(_id, invariant) {
      if (!isDba()) refuse("role_required_dba");
      if (!budgets.delete(invariant)) refuse("not_found");
      staleAll();
      return listBudgets();
    },
    async rehearse(id, expectedVersion) {
      const c = casLoad(id, expectedVersion);
      if (c.request.status !== "linted" && !c.request.status.startsWith("rehearsed_")) refuse("invalid_transition");
      const p = proofs["CR-3"]!; // the green schema example
      c.proof = p;
      c.verdict = p.verdict;
      c.request.status = "rehearsed_green";
      c.version += 1;
      return step(c);
    },
  };
}

const fail = (code: string, message: string): DecisionResult => ({ ok: false, error: { code, message } });
const actionTo: Record<DecisionAction, ChangeRequest["status"]> = {
  approve: "approved",
  approve_with_exception: "approved_with_exception",
  reject: "rejected",
};

/**
 * The fixture server's decision rules. Checked independently of the console's decisionAvailability so
 * that a UI bug cannot demonstrate a forbidden flow: role, state, compare-and-swap, author ≠ approver,
 * verdict, reason and environment.
 */
function decideFixture(viewer: Viewer, c: ChangeDetail | undefined, req: DecisionRequest): DecisionResult {
  if (!Object.hasOwn(actionTo, req.action)) return fail("invalid_action", `Unknown action: ${String(req.action)}.`);
  if (viewer.kind !== "session" || viewer.role !== "dba") return fail("forbidden", "Only a DBA of this team can decide.");
  if (!c) return fail("not_found", "Change request not found.");
  const proof = c.proof;
  if (!c.request.status.startsWith("rehearsed_") || !proof) {
    return fail("invalid_state", `Nothing to decide: the change is ${c.request.status.replace(/_/g, " ")}.`);
  }
  if (c.version !== req.expected_version || proof.proof_digest !== req.proof_digest || proof.manifest_sha !== req.manifest_sha) {
    return fail("proof_changed", "The proof changed since you loaded it.");
  }
  const reason = req.reason?.trim() ?? "";
  if (req.action !== "reject") {
    if (viewer.user_id === c.author_owner) return fail("author_cannot_approve", "The author of a change cannot approve it.");
    if (req.action === "approve" && proof.verdict !== "green") return fail("verdict_not_green", "Only a green proof can be approved.");
    if (req.action === "approve_with_exception") {
      if (proof.verdict !== "amber") return fail("exception_not_allowed", "Exceptions are allowed only for amber proofs.");
      if (reason.length < EXCEPTION_REASON_MIN) {
        return fail("reason_required", `An exception needs a reason of at least ${EXCEPTION_REASON_MIN} characters.`);
      }
    }
    if (!c.environments.some((e) => e.id === req.environment_id)) return fail("environment_required", "Choose a known target environment.");
  } else if (reason.length === 0) {
    return fail("reason_required", "A rejection needs a reason.");
  }
  const to = actionTo[req.action];
  c.request.status = to;
  c.version += 1;
  return { ok: true, status: to };
}

export function viewerKeyFromSearch(search: string): FixtureViewerKey {
  const as = new URLSearchParams(search).get("as");
  return as && as in fixtureViewers ? (as as FixtureViewerKey) : "dba";
}
