import type { DecisionAction, Viewer } from "@/api/types";
import type { ChangeStatus, Verdict } from "@/schema";

export interface ActionState {
  enabled: boolean;
  /** Why the action is disabled; always set when enabled is false. */
  reason?: string;
}

export const EXCEPTION_REASON_MIN = 20;

/**
 * Mirrors the server's approval precedence (.ai/specs/2026-11-28-approval.md) so the console can say
 * why an action is unavailable. The server remains the authority; this only explains.
 */
export function decisionAvailability(
  viewer: Viewer,
  change: { status: ChangeStatus; author_owner: string },
  verdict: Verdict | null,
): Record<DecisionAction, ActionState> {
  const all = (reason: string) => ({
    approve: { enabled: false, reason },
    approve_with_exception: { enabled: false, reason },
    reject: { enabled: false, reason },
  });
  if (viewer.kind === "agent_token") return all("Agent tokens cannot approve or reject changes.");
  if (viewer.role !== "dba") return all("Only a DBA of this team can approve or reject.");
  if (change.status === "stale")
    return all("The proof is stale: the change or its inputs changed. Re-lint and rehearse again.");
  if (!change.status.startsWith("rehearsed_") || verdict === null)
    return all(`Nothing to decide: the change is ${change.status.replace(/_/g, " ")}.`);

  const isAuthor = viewer.user_id === change.author_owner;
  const authorReason = "You authored this change (or own the token that did). Another DBA must approve it.";

  const approve: ActionState = isAuthor
    ? { enabled: false, reason: authorReason }
    : verdict === "green"
      ? { enabled: true }
      : verdict === "red"
        ? { enabled: false, reason: "The proof is red: approval is not possible." }
        : { enabled: false, reason: "The proof is amber: approve with exception and a reason instead." };

  const approve_with_exception: ActionState = isAuthor
    ? { enabled: false, reason: authorReason }
    : verdict === "amber"
      ? { enabled: true }
      : verdict === "red"
        ? { enabled: false, reason: "Exceptions are not allowed for red proofs." }
        : { enabled: false, reason: "The proof is green: use Approve." };

  return { approve, approve_with_exception, reject: { enabled: true } };
}
