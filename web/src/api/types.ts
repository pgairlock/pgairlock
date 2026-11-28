import type { ChangeRequest, ChangeStatus, Proof, Verdict } from "@/schema";

export type Role = "developer" | "dba";

/** The signed-in principal as the console sees it. */
export interface Viewer {
  user_id: string;
  name: string;
  /** Role in the team that owns the change being viewed. */
  role: Role;
  kind: "session" | "agent_token";
  /** Role per team id (from `GET /me`); absent in fixtures, where `role` applies everywhere. */
  roles?: Record<string, Role>;
}

export interface Project {
  id: string;
  name: string;
  team_id: string;
}

export type ConnectionKind = "lab_golden" | "lab_target" | "other";

/** An environment of a project. The DSN is only ever shown masked; the secret is never returned. */
export interface Connection {
  id: string;
  env: string;
  kind: ConnectionKind;
  dsn_masked: string;
  system_identifier?: string;
}

export interface ConnectionInput {
  env: string;
  kind: ConnectionKind;
  dsn: string;
  system_identifier?: string;
}

/** Absent fields are unchanged. The DSN is sent, never read back. */
export interface ConnectionPatch {
  env?: string;
  dsn?: string;
  system_identifier?: string;
}

/** A lock budget: `<kind>.<schema>.<table>` → milliseconds. */
export interface Budget {
  invariant: string;
  budget_ms: number;
}

/** A migration file as sent to the server: V (forward) and optional U (undo). */
export interface ChangeFileInput {
  kind: "V" | "U";
  name: string;
  sql: string;
  transactional: boolean;
}

export interface LintFinding {
  rule: string;
  statement: number;
  message: string;
}

/** The result of a create, edit, lint or rehearse step: what the next step must send. */
export interface ChangeStep {
  id: string;
  status: ChangeStatus;
  version: number;
  findings: LintFinding[];
}

export interface Environment {
  id: string;
  name: string;
  kind: "lab_target" | "other";
}

/** Console view of a change request: the schema document plus resolved authorship. */
export interface ChangeView {
  request: ChangeRequest;
  team: string;
  team_id: string;
  project_id: string;
  /** User id of the author, or of the owner of the token that authored it (R02). */
  author_owner: string;
  author_label: string;
  updated_at: string;
  verdict: Verdict | null;
  /** Monotonic version used for compare-and-swap decisions. */
  version: number;
}

export interface ChangeDetail extends ChangeView {
  proof: Proof | null;
  environments: Environment[];
}

export type DecisionAction = "approve" | "approve_with_exception" | "reject";

export interface DecisionRequest {
  action: DecisionAction;
  change_id: string;
  proof_digest: string;
  manifest_sha: string;
  environment_id?: string;
  reason?: string;
  expected_version: number;
}

export interface DecisionResult {
  ok: boolean;
  status?: ChangeRequest["status"];
  error?: { code: string; message: string };
}

/**
 * The console's only way to reach the server: `createHttpApi` (REST, src/api/http.ts) in the app,
 * `createFixtureApi` (in memory) in tests and the fixture preview.
 */
export interface Api {
  /** Opens a cookie session. Fixtures: no-op. */
  login(email: string, password: string): Promise<void>;
  logout(): Promise<void>;
  me(): Promise<Viewer>;
  listChanges(): Promise<ChangeView[]>;
  getChange(id: string): Promise<ChangeDetail>;
  decide(req: DecisionRequest): Promise<DecisionResult>;

  listProjects(): Promise<Project[]>;
  getProject(id: string): Promise<Project>;
  listProjectChanges(projectId: string): Promise<ChangeView[]>;
  listConnections(projectId: string): Promise<Connection[]>;
  createConnection(projectId: string, input: ConnectionInput): Promise<Connection>;
  listBudgets(projectId: string): Promise<Budget[]>;
  /** Sets one budget (DBA); proofs of the project become stale. Returns all budgets. */
  setBudget(projectId: string, invariant: string, budgetMs: number): Promise<Budget[]>;
  createChange(projectId: string, input: { title: string; intent?: string; files: ChangeFileInput[] }): Promise<ChangeStep>;
  /** Title and intent of a draft (author or DBA); the status is unchanged. */
  updateChange(id: string, expectedVersion: number, meta: { title?: string; intent?: string }): Promise<ChangeStep>;
  /** Deletes a draft (author or DBA; draft or linted only). */
  deleteChange(id: string, expectedVersion: number): Promise<void>;
  /** A new DSN revokes the live approvals bound to the environment; the result says how many. */
  updateConnection(id: string, patch: ConnectionPatch): Promise<Connection & { revoked_approvals: number }>;
  deleteConnection(id: string): Promise<void>;
  /** Removes a budget (DBA); proofs of the project become stale. Returns the remaining budgets. */
  deleteBudget(projectId: string, invariant: string): Promise<Budget[]>;
  /** Replaces the files (compare-and-swap on the version). */
  editChange(id: string, expectedVersion: number, files: ChangeFileInput[]): Promise<ChangeStep>;
  lint(id: string, expectedVersion: number): Promise<ChangeStep>;
  rehearse(id: string, expectedVersion: number): Promise<ChangeStep>;
}
