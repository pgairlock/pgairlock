import type { ChangeRequest, Proof, Verdict } from "@/schema";

export type Role = "developer" | "dba";

/** The signed-in principal as the console sees it. */
export interface Viewer {
  user_id: string;
  name: string;
  /** Role in the team that owns the change being viewed. */
  role: Role;
  kind: "session" | "agent_token";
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
}
