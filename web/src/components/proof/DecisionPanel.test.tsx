import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { Proof } from "@/schema";
import type { DecisionRequest, DecisionResult, Environment, Viewer } from "@/api/types";
import red from "@/fixtures/proof-red.json";
import amber from "@/fixtures/proof-amber.json";
import green from "@/fixtures/proof-green.json";
import { DecisionPanel } from "./DecisionPanel";

const dba: Viewer = { user_id: "u-dba-1", name: "Dana", role: "dba", kind: "session" };
const dev: Viewer = { user_id: "u-dev-1", name: "Ade", role: "developer", kind: "session" };
const agent: Viewer = { user_id: "u-dev-1", name: "agent", role: "developer", kind: "agent_token" };
const envs = [{ id: "env-1", name: "lab target", kind: "lab_target" as const }];

interface Opts {
  author?: string;
  status?: string;
  version?: number;
  environments?: Environment[];
  onDecide?: (req: DecisionRequest) => Promise<DecisionResult>;
}

function panel(viewer: Viewer, proof: Proof, opts: Opts, onDecide: (req: DecisionRequest) => Promise<DecisionResult>) {
  return (
    <DecisionPanel
      viewer={viewer}
      change={{
        id: proof.change.id,
        status: (opts.status ?? `rehearsed_${proof.verdict}`) as never,
        author_owner: opts.author ?? "u-someone-else",
        version: opts.version ?? 3,
      }}
      proof={proof}
      environments={opts.environments ?? envs}
      onDecide={onDecide}
    />
  );
}

function setup(viewer: Viewer, proof: Proof, opts: Opts = {}) {
  const onDecide = vi.fn(opts.onDecide ?? (async (_req: DecisionRequest): Promise<DecisionResult> => ({ ok: true, status: "approved" })));
  const r = render(panel(viewer, proof, opts, onDecide));
  const rerender = (p: Proof, o: Opts = {}) => r.rerender(panel(viewer, p, { ...opts, ...o }, onDecide));
  return { onDecide, rerender, user: userEvent.setup() };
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

const typeId = (user: ReturnType<typeof userEvent.setup>, id: string) => user.type(screen.getByLabelText(`Type ${id} to confirm`), id);

describe("DecisionPanel binds the confirmation to what was shown", () => {
  const changedProof = () => ({ ...structuredClone(P.green), proof_digest: "f".repeat(64) });

  it("props refresh while open: confirmation closes with a notice and the old snapshot cannot be submitted", async () => {
    const { user, onDecide, rerender } = setup(dba, P.green);
    await user.click(approveBtn());
    await typeId(user, "CR-3");
    expect(screen.getByRole("button", { name: "Confirm approve" })).toBeEnabled();
    rerender(changedProof());
    expect(screen.queryByRole("group", { name: /Confirm/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Confirm approve" })).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent(/changed while the confirmation was open/);
    expect(onDecide).not.toHaveBeenCalled();
  });

  it.each([
    ["version", { version: 4 }],
    ["availability (stale)", { status: "stale" }],
    ["environments", { environments: [{ id: "env-2", name: "other target", kind: "other" as const }] }],
  ])("a change of %s while open invalidates the confirmation", async (_n, o) => {
    const { user, onDecide, rerender } = setup(dba, P.green);
    await user.click(approveBtn());
    await typeId(user, "CR-3");
    rerender(P.green, o);
    expect(screen.queryByRole("group", { name: /Confirm/ })).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent(/changed while the confirmation was open/);
    expect(onDecide).not.toHaveBeenCalled();
  });

  it("a refresh with identical content keeps the confirmation open", async () => {
    const { user, rerender } = setup(dba, P.green);
    await user.click(approveBtn());
    await typeId(user, "CR-3");
    rerender(structuredClone(P.green));
    expect(screen.getByRole("button", { name: "Confirm approve" })).toBeEnabled();
  });
});

describe("DecisionPanel failures", () => {
  it("a rejected onDecide shows an error, resets busy and allows retry", async () => {
    let fail = true;
    const { user, onDecide } = setup(dba, P.green, {
      onDecide: async () => {
        if (fail) throw new Error("network down");
        return { ok: true, status: "approved" };
      },
    });
    await user.click(approveBtn());
    await typeId(user, "CR-3");
    await user.click(screen.getByRole("button", { name: "Confirm approve" }));
    expect(screen.getByRole("status")).toHaveTextContent("network down");
    const confirm = screen.getByRole("button", { name: "Confirm approve" });
    expect(confirm).toBeEnabled();
    fail = false;
    await user.click(confirm);
    expect(onDecide).toHaveBeenCalledTimes(2);
    expect(screen.getByRole("status")).toHaveTextContent("Decision recorded: approved.");
  });
});

describe("DecisionPanel action switching and reasons", () => {
  it("switching reject → approve clears the typed id and reason", async () => {
    const { user } = setup(dba, P.green);
    await user.click(screen.getByRole("button", { name: "Reject" }));
    await user.type(screen.getByLabelText(/Reason/), "Not today, please.");
    await typeId(user, "CR-3");
    await user.click(approveBtn());
    expect(screen.getByLabelText("Type CR-3 to confirm")).toHaveValue("");
    expect(screen.getByRole("button", { name: "Confirm approve" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Reject" }));
    expect(screen.getByLabelText(/Reason/)).toHaveValue("");
  });

  it("reject confirmation shows the environment", async () => {
    const { user } = setup(dba, P.green);
    await user.click(screen.getByRole("button", { name: "Reject" }));
    expect(screen.getByRole("group", { name: "Confirm: Reject" })).toHaveTextContent("lab target");
  });

  it("reject requires a reason (negative)", async () => {
    const { user, onDecide } = setup(dba, P.red);
    await user.click(screen.getByRole("button", { name: "Reject" }));
    await typeId(user, "CR-1");
    const confirm = screen.getByRole("button", { name: "Confirm reject" });
    expect(confirm).toBeDisabled();
    await user.type(screen.getByLabelText(/Reason/), "   ");
    expect(confirm).toBeDisabled();
    await user.type(screen.getByLabelText(/Reason/), "Takes SHARE lock");
    expect(confirm).toBeEnabled();
    await user.click(confirm);
    expect(onDecide).toHaveBeenCalledWith(expect.objectContaining({ action: "reject", reason: "Takes SHARE lock" }));
  });

  it("DBA who authored an amber change cannot approve with exception (negative)", async () => {
    const { user, onDecide } = setup(dba, P.amber, { author: "u-dba-1" });
    const exc = screen.getByRole("button", { name: "Approve with exception" });
    expect(exc).toHaveAttribute("aria-disabled", "true");
    expect(exc).toHaveAccessibleDescription(/You authored this change/);
    await user.click(exc);
    expect(screen.queryByRole("group", { name: /Confirm/ })).toBeNull();
    expect(onDecide).not.toHaveBeenCalled();
  });
});
