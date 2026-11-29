import type { Viewer } from "@/api/types";
import { budgetWrite, connectionWrite, deleteChange, editChange, lintAction, metadataEdit, rehearseAction, roleIn } from "./permissions";

describe("deleting a draft change request", () => {
  const dbaV: Viewer = { user_id: "1", name: "dba", role: "dba", kind: "session", roles: { "10": "dba" } };
  const devV: Viewer = { user_id: "2", name: "dev", role: "developer", kind: "session", roles: { "10": "developer" } };
  const agentV: Viewer = { user_id: "2", name: "agent", role: "developer", kind: "agent_token" };
  it("allows the author and a DBA of the team, for draft and linted", () => {
    expect(deleteChange(devV, "10", { status: "draft", author_owner: "2" })).toEqual({ enabled: true });
    expect(deleteChange(dbaV, "10", { status: "linted", author_owner: "2" })).toEqual({ enabled: true });
  });
  it("refuses another developer, agent tokens and changes with a proof (negative)", () => {
    expect(deleteChange(devV, "10", { status: "draft", author_owner: "9" })).toEqual({
      enabled: false,
      reason: "Only the author or a DBA of this team can delete this change request.",
    });
    expect(deleteChange(agentV, "10", { status: "draft", author_owner: "2" })).toEqual({ enabled: false, reason: "Agent tokens cannot delete change requests." });
    expect(deleteChange(dbaV, "10", { status: "rehearsed_green", author_owner: "2" })).toEqual({
      enabled: false,
      reason: "Only draft change requests can be deleted. This one is rehearsed green.",
    });
  });
  it("refuses a draft that was rehearsed before: it has a proof (negative)", () => {
    const reason = "This change was rehearsed before and has a proof, so it cannot be deleted.";
    expect(deleteChange(dbaV, "10", { status: "linted", author_owner: "2", had_proof: true })).toEqual({ enabled: false, reason });
    expect(deleteChange(devV, "10", { status: "draft", author_owner: "2", had_proof: true })).toEqual({ enabled: false, reason });
    expect(metadataEdit({ status: "draft", had_proof: true })).toEqual({
      enabled: false,
      reason: "This change was rehearsed before and has a proof, so its title and intent cannot change.",
    });
    expect(metadataEdit({ status: "draft", had_proof: false })).toEqual({ enabled: true });
  });
});

const dba: Viewer = { user_id: "1", name: "dba", role: "dba", kind: "session", roles: { "10": "dba", "20": "developer" } };
const dev: Viewer = { user_id: "2", name: "dev", role: "developer", kind: "session", roles: { "10": "developer" } };
const agent: Viewer = { user_id: "2", name: "agent", role: "developer", kind: "agent_token" };

describe("role in the project's team", () => {
  it("uses the team's role, not the highest role anywhere", () => {
    expect(roleIn(dba, "10")).toBe("dba");
    expect(roleIn(dba, "20")).toBe("developer");
  });
  it("falls back to the viewer's role when team roles are unknown (fixtures)", () => {
    expect(roleIn(agent, "10")).toBe("developer");
  });
});

describe("connections and budgets are DBA only", () => {
  it("allows a DBA of the team", () => {
    expect(connectionWrite(dba, "10")).toEqual({ enabled: true });
    expect(budgetWrite(dba, "10")).toEqual({ enabled: true });
  });
  it("refuses a developer with the reason (negative)", () => {
    expect(connectionWrite(dev, "10")).toEqual({ enabled: false, reason: "Only a DBA of this team can add or change connections." });
    expect(budgetWrite(dev, "10")).toEqual({ enabled: false, reason: "Only a DBA of this team can set lock budgets." });
  });
  it("refuses a DBA of another team (negative)", () => {
    expect(budgetWrite(dba, "20").enabled).toBe(false);
  });
  it("refuses agent tokens (negative)", () => {
    expect(connectionWrite(agent, "10")).toEqual({ enabled: false, reason: "Agent tokens cannot change connections or budgets." });
  });
});

describe("editing a draft change request", () => {
  it("allows the author and a DBA of the team", () => {
    expect(editChange(dev, "10", { status: "draft", author_owner: "2" })).toEqual({ enabled: true });
    expect(editChange(dba, "10", { status: "linted", author_owner: "2" })).toEqual({ enabled: true });
  });
  it("refuses another developer (negative)", () => {
    expect(editChange(dev, "10", { status: "draft", author_owner: "9" })).toEqual({
      enabled: false,
      reason: "Only the author or a DBA of this team can edit this change request.",
    });
  });
  it("refuses a change that already has a proof (negative)", () => {
    expect(editChange(dev, "10", { status: "rehearsed_green", author_owner: "2" })).toEqual({
      enabled: false,
      reason: "Only draft change requests can be edited here. This one is rehearsed green.",
    });
  });
});

describe("lint and rehearse follow the state machine", () => {
  it.each([
    ["draft", true, false],
    ["stale", true, false],
    ["linted", false, true],
    ["rehearsed_red", false, true],
    ["approved", false, false],
    ["rejected", false, false],
  ] as const)("%s: lint %s, rehearse %s", (status, lint, rehearse) => {
    expect(lintAction(status).enabled).toBe(lint);
    expect(rehearseAction(status).enabled).toBe(rehearse);
  });
  it("says why rehearse is unavailable", () => {
    expect(rehearseAction("draft")).toEqual({ enabled: false, reason: "Lint the change before rehearsing it." });
    expect(lintAction("approved")).toEqual({ enabled: false, reason: "Nothing to lint: the change is approved." });
  });
});
