import { createFixtureApi, type FixtureViewerKey } from "./fixtures";
import type { DecisionAction, DecisionRequest } from "./types";

const longReason = "Read probe was cut off; accepted for this lab run.";

async function decide(as: FixtureViewerKey, id: string, action: DecisionAction, over: Partial<DecisionRequest> = {}) {
  const api = createFixtureApi(as);
  const c = await api.getChange(id);
  const req: DecisionRequest = {
    action,
    change_id: id,
    proof_digest: c.proof!.proof_digest,
    manifest_sha: c.proof!.manifest_sha,
    environment_id: action === "reject" ? undefined : c.environments[0]!.id,
    reason: action === "approve" ? undefined : longReason,
    expected_version: c.version,
    ...over,
  };
  return { res: await api.decide(req), api };
}

const code = (r: { res: { ok: boolean; error?: { code: string } } }) => (r.res.ok ? "ok" : r.res.error?.code);

describe("fixture decide enforces the approval rules", () => {
  it("allows the permitted flows", async () => {
    expect(code(await decide("dba", "CR-3", "approve"))).toBe("ok");
    expect(code(await decide("dba", "CR-2", "approve_with_exception"))).toBe("ok");
    expect(code(await decide("dba", "CR-1", "reject"))).toBe("ok");
  });

  it("refuses a non-DBA", async () => {
    expect(code(await decide("developer", "CR-3", "approve"))).toBe("forbidden");
    expect(code(await decide("developer", "CR-1", "reject"))).toBe("forbidden");
  });

  it("refuses the author approving, including with an exception", async () => {
    expect(code(await decide("dba-author", "CR-2", "approve_with_exception"))).toBe("author_cannot_approve");
    expect(code(await decide("dba-author", "CR-2", "approve"))).toBe("author_cannot_approve");
  });

  it("lets the author reject", async () => {
    expect(code(await decide("dba-author", "CR-2", "reject"))).toBe("ok");
  });

  it("refuses approve unless the proof is green", async () => {
    expect(code(await decide("dba", "CR-2", "approve"))).toBe("verdict_not_green");
    expect(code(await decide("dba", "CR-1", "approve"))).toBe("verdict_not_green");
  });

  it("refuses an exception unless the proof is amber with a reason of at least 20 characters", async () => {
    expect(code(await decide("dba", "CR-1", "approve_with_exception"))).toBe("exception_not_allowed");
    expect(code(await decide("dba", "CR-3", "approve_with_exception"))).toBe("exception_not_allowed");
    expect(code(await decide("dba", "CR-2", "approve_with_exception", { reason: "a".repeat(19) }))).toBe("reason_required");
    expect(code(await decide("dba", "CR-2", "approve_with_exception", { reason: ` ${"a".repeat(19)} ` }))).toBe("reason_required");
  });

  it("refuses reject without a reason", async () => {
    expect(code(await decide("dba", "CR-1", "reject", { reason: undefined }))).toBe("reason_required");
    expect(code(await decide("dba", "CR-1", "reject", { reason: "   " }))).toBe("reason_required");
  });

  it("refuses approvals without a known environment", async () => {
    expect(code(await decide("dba", "CR-3", "approve", { environment_id: undefined }))).toBe("environment_required");
    expect(code(await decide("dba", "CR-3", "approve", { environment_id: "env-prod" }))).toBe("environment_required");
  });

  it("refuses a version, digest or manifest mismatch", async () => {
    expect(code(await decide("dba", "CR-3", "approve", { expected_version: 2 }))).toBe("proof_changed");
    expect(code(await decide("dba", "CR-3", "approve", { proof_digest: "0".repeat(64) }))).toBe("proof_changed");
    expect(code(await decide("dba", "CR-3", "approve", { manifest_sha: "0".repeat(64) }))).toBe("proof_changed");
  });

  it("refuses an unknown action", async () => {
    expect(code(await decide("dba", "CR-3", "deploy" as DecisionAction))).toBe("invalid_action");
  });

  it("refuses a second decision on an already decided change", async () => {
    const { api } = await decide("dba", "CR-3", "approve");
    const c = await api.getChange("CR-3");
    const res = await api.decide({
      action: "reject", change_id: "CR-3", proof_digest: c.proof!.proof_digest, manifest_sha: c.proof!.manifest_sha,
      reason: "changed my mind", expected_version: c.version,
    });
    expect(res.error?.code).toBe("invalid_state");
  });

  it("refuses an unknown change", async () => {
    expect(code(await decide("dba", "CR-3", "approve", { change_id: "CR-9" }))).toBe("not_found");
  });
});
