import type { Role, Viewer } from "@/api/types";
import type { ChangeStatus } from "@/schema";
import type { ActionState } from "./decision";

// Mirrors the authz scope matrix and the approval state machine (.ai/specs) so the console can say
// why an action is unavailable. The server remains the authority; this only explains.

/** The viewer's role in a team; falls back to the viewer's role when team roles are unknown. */
export function roleIn(viewer: Viewer, teamId: string): Role {
  return viewer.roles?.[teamId] ?? viewer.role;
}

const agentReason = "Agent tokens cannot change connections or budgets.";

function dbaOnly(viewer: Viewer, teamId: string, reason: string): ActionState {
  if (viewer.kind === "agent_token") return { enabled: false, reason: agentReason };
  return roleIn(viewer, teamId) === "dba" ? { enabled: true } : { enabled: false, reason };
}

export const connectionWrite = (viewer: Viewer, teamId: string) =>
  dbaOnly(viewer, teamId, "Only a DBA of this team can add or change connections.");

export const budgetWrite = (viewer: Viewer, teamId: string) => dbaOnly(viewer, teamId, "Only a DBA of this team can set lock budgets.");

const human = (s: ChangeStatus) => s.replace(/_/g, " ");
const editable: ChangeStatus[] = ["draft", "linted"];

/** Editing files of a draft (no proof yet): the author or a DBA of the team. */
export function editChange(viewer: Viewer, teamId: string, change: { status: ChangeStatus; author_owner: string }): ActionState {
  if (!editable.includes(change.status)) {
    return { enabled: false, reason: `Only draft change requests can be edited here. This one is ${human(change.status)}.` };
  }
  if (viewer.user_id === change.author_owner || (viewer.kind === "session" && roleIn(viewer, teamId) === "dba")) return { enabled: true };
  return { enabled: false, reason: "Only the author or a DBA of this team can edit this change request." };
}

/** Deleting a draft (draft or linted): the author or a DBA of the team; never an agent token. */
export function deleteChange(viewer: Viewer, teamId: string, change: { status: ChangeStatus; author_owner: string; had_proof?: boolean }): ActionState {
  if (viewer.kind === "agent_token") return { enabled: false, reason: "Agent tokens cannot delete change requests." };
  if (!editable.includes(change.status)) {
    return { enabled: false, reason: `Only draft change requests can be deleted. This one is ${human(change.status)}.` };
  }
  if (change.had_proof) return { enabled: false, reason: "This change was rehearsed before and has a proof, so it cannot be deleted." };
  if (viewer.user_id === change.author_owner || roleIn(viewer, teamId) === "dba") return { enabled: true };
  return { enabled: false, reason: "Only the author or a DBA of this team can delete this change request." };
}

/**
 * Title and intent: only while the change is a draft that never had a proof (approval spec R08). A change
 * back in draft or linted after a rehearsal keeps its proof history. Who may edit is checked by editChange.
 */
export function metadataEdit(change: { status: ChangeStatus; had_proof?: boolean }): ActionState {
  if (!editable.includes(change.status)) {
    return { enabled: false, reason: `Only draft change requests can change their title and intent. This one is ${human(change.status)}.` };
  }
  if (change.had_proof) return { enabled: false, reason: "This change was rehearsed before and has a proof, so its title and intent cannot change." };
  return { enabled: true };
}

/** Lint: from draft or stale (state machine). */
export function lintAction(status: ChangeStatus): ActionState {
  if (status === "draft" || status === "stale") return { enabled: true };
  if (status === "linted") return { enabled: false, reason: "Already linted. Rehearse it next." };
  return { enabled: false, reason: `Nothing to lint: the change is ${human(status)}.` };
}

/** Rehearse: from linted or any rehearsed status. */
export function rehearseAction(status: ChangeStatus): ActionState {
  if (status === "linted" || status.startsWith("rehearsed_")) return { enabled: true };
  if (status === "draft" || status === "stale") return { enabled: false, reason: "Lint the change before rehearsing it." };
  return { enabled: false, reason: `Nothing to rehearse: the change is ${human(status)}.` };
}
