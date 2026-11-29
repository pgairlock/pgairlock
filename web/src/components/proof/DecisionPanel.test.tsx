import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { Proof } from "@/schema";
import type { DecisionRequest, Viewer } from "@/api/types";
import red from "@/fixtures/proof-red.json";
import amber from "@/fixtures/proof-amber.json";
import green from "@/fixtures/proof-green.json";
import { DecisionPanel } from "./DecisionPanel";

const dba: Viewer = { user_id: "u-dba-1", name: "Dana", role: "dba", kind: "session" };
const dev: Viewer = { user_id: "u-dev-1", name: "Ade", role: "developer", kind: "session" };
const agent: Viewer = { user_id: "u-dev-1", name: "agent", role: "developer", kind: "agent_token" };
const envs = [{ id: "env-1", name: "lab target", kind: "lab_target" as const }];

function setup(viewer: Viewer, proof: Proof, opts: { author?: string; status?: string } = {}) {
  const onDecide = vi.fn(async (_req: DecisionRequest) => ({ ok: true, status: "approved" as const }));
  render(
    <DecisionPanel
      viewer={viewer}
      change={{
        id: proof.change.id,
        status: (opts.status ?? `rehearsed_${proof.verdict}`) as never,
        author_owner: opts.author ?? "u-someone-else",
        version: 3,
      }}
      proof={proof}
      environments={envs}
      onDecide={onDecide}
    />,
  );
  return { onDecide, user: userEvent.setup() };
}

const P = { red: red as unknown as Proof, amber: amber as unknown as Proof, green: green as unknown as Proof };
const approveBtn = () => screen.getByRole("button", { name: "Approve" });

describe("DecisionPanel disabled states (negative)", () => {
  it("developer: every action disabled with the reason read with the button", () => {
    setup(dev, P.green);
    for (const name of ["Approve", "Approve with exception", "Reject"]) {
      const b = screen.getByRole("button", { name });
      expect(b).toHaveAttribute("aria-disabled", "true");
      expect(b).toHaveAccessibleDescription("Only a DBA of this team can approve or reject.");
    }
  });

  it("agent token: disabled", () => {
    setup(agent, P.green);
    expect(approveBtn()).toHaveAccessibleDescription("Agent tokens cannot approve or reject changes.");
  });

  it("DBA who authored the change cannot approve; reject stays available", () => {
    setup(dba, P.green, { author: "u-dba-1" });
    expect(approveBtn()).toHaveAttribute("aria-disabled", "true");
    expect(approveBtn()).toHaveAccessibleDescription(/You authored this change/);
    expect(screen.getByRole("button", { name: "Reject" })).toHaveAttribute("aria-disabled", "false");
  });

  it("red proof: approve and exception disabled", () => {
    setup(dba, P.red);
    expect(approveBtn()).toHaveAccessibleDescription("The proof is red: approval is not possible.");
    expect(screen.getByRole("button", { name: "Approve with exception" })).toHaveAccessibleDescription(
      "Exceptions are not allowed for red proofs.",
    );
  });

  it("amber proof: approve disabled, exception enabled", () => {
    setup(dba, P.amber);
    expect(approveBtn()).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("button", { name: "Approve with exception" })).toHaveAttribute("aria-disabled", "false");
  });

  it("stale change: all disabled", () => {
    setup(dba, P.green, { status: "stale" });
    expect(approveBtn()).toHaveAccessibleDescription(/stale/);
  });

  it("clicking a disabled action opens nothing", async () => {
    const { user, onDecide } = setup(dev, P.green);
    await user.click(approveBtn());
    expect(screen.queryByRole("group", { name: /Confirm/ })).toBeNull();
    expect(onDecide).not.toHaveBeenCalled();
  });
});

describe("DecisionPanel exact-content confirmation", () => {
  it("shows digest, manifest and environment and requires typing the change id", async () => {
    const { user, onDecide } = setup(dba, P.green);
    await user.click(approveBtn());
    const group = screen.getByRole("group", { name: "Confirm: Approve" });
    expect(group).toHaveFocus();
    expect(group).toHaveTextContent(P.green.proof_digest);
    expect(group).toHaveTextContent(P.green.manifest_sha);
    expect(group).toHaveTextContent("lab target");
    const confirm = screen.getByRole("button", { name: "Confirm approve" });
    expect(confirm).toBeDisabled();
    await user.type(screen.getByLabelText("Type CR-3 to confirm"), "CR-");
    expect(confirm).toBeDisabled();
    await user.type(screen.getByLabelText("Type CR-3 to confirm"), "3");
    expect(confirm).toBeEnabled();
    await user.click(confirm);
    expect(onDecide).toHaveBeenCalledWith({
      action: "approve",
      change_id: "CR-3",
      proof_digest: P.green.proof_digest,
      manifest_sha: P.green.manifest_sha,
      environment_id: "env-1",
      reason: undefined,
      expected_version: 3,
    });
    expect(screen.getByRole("status")).toHaveTextContent("Decision recorded: approved.");
  });

  it("exception needs a reason of at least 20 characters (19 is refused)", async () => {
    const { user } = setup(dba, P.amber);
    await user.click(screen.getByRole("button", { name: "Approve with exception" }));
    await user.type(screen.getByLabelText("Type CR-2 to confirm"), "CR-2");
    const confirm = screen.getByRole("button", { name: "Confirm approve with exception" });
    await user.type(screen.getByLabelText(/Reason/), "a".repeat(19));
    expect(confirm).toBeDisabled();
    await user.type(screen.getByLabelText(/Reason/), "a");
    expect(confirm).toBeEnabled();
  });

  it("Escape cancels and returns focus to the trigger", async () => {
    const { user } = setup(dba, P.green);
    await user.click(approveBtn());
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("group", { name: /Confirm/ })).toBeNull();
    expect(approveBtn()).toHaveFocus();
  });
});
