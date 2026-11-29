import type { ChangeRequest, Proof } from "@/schema";
import red from "@/fixtures/proof-red.json";
import amber from "@/fixtures/proof-amber.json";
import green from "@/fixtures/proof-green.json";
import type { Api, ChangeDetail, DecisionRequest, DecisionResult, Environment, Viewer } from "./types";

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
      team: "payments", author_owner: "u-dev-1", author_label: "Ade (developer)",
      updated_at: "2026-11-28T10:02:00Z", verdict: p1.verdict, version: 3, proof: p1, environments,
    },
    {
      request: request("CR-2", "Add orders.note", { kind: "user", id: "u-dba-2" }, p2),
      team: "payments", author_owner: "u-dba-2", author_label: "Bo (DBA)",
      updated_at: "2026-11-28T11:02:00Z", verdict: p2.verdict, version: 3, proof: p2, environments,
    },
    {
      request: request("CR-3", "Index customer_interactions.customer_id concurrently", { kind: "token", id: "tok_agent_1" }, p3),
      team: "payments", author_owner: "u-dev-1", author_label: "agent token tok_agent_1 (owner: Ade)",
      updated_at: "2026-11-28T12:02:00Z", verdict: p3.verdict, version: 3, proof: p3, environments,
    },
  ];
}

/** In-memory Api over the schema example proofs. Decisions change only this memory. */
export function createFixtureApi(viewerKey: FixtureViewerKey = "dba"): Api {
  const changes = seed();
  const viewer: Viewer = fixtureViewers[viewerKey];
  const find = (id: string) => changes.find((c) => c.request.id === id);
  return {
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
      const c = find(req.change_id);
      if (!c) return { ok: false, error: { code: "not_found", message: "Change request not found." } };
      if (c.version !== req.expected_version || c.request.proof_digest !== req.proof_digest) {
        return { ok: false, error: { code: "proof_changed", message: "The proof changed since you loaded it." } };
      }
      const to = req.action === "approve" ? "approved" : req.action === "reject" ? "rejected" : "approved_with_exception";
      c.request.status = to;
      c.version += 1;
      return { ok: true, status: to };
    },
  };
}

export function viewerKeyFromSearch(search: string): FixtureViewerKey {
  const as = new URLSearchParams(search).get("as");
  return as && as in fixtureViewers ? (as as FixtureViewerKey) : "dba";
}
