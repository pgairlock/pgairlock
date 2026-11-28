import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ConfirmDialog } from "./ConfirmDialog";

function setup(onConfirm = vi.fn(async () => {}), onCancel = vi.fn()) {
  render(
    <ConfirmDialog title="Delete CR-4?" confirmLabel="Delete draft" onConfirm={onConfirm} onCancel={onCancel}>
      This cannot be undone.
    </ConfirmDialog>,
  );
  return { onConfirm, onCancel };
}

describe("confirmation dialog", () => {
  it("is a labelled modal dialog that takes focus", () => {
    setup();
    const d = screen.getByRole("dialog", { name: "Delete CR-4?" });
    expect(d).toHaveAttribute("aria-modal", "true");
    expect(d).toHaveAccessibleDescription("This cannot be undone.");
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
  });

  it("confirms with the confirm button", async () => {
    const user = userEvent.setup();
    const { onConfirm, onCancel } = setup();
    await user.click(screen.getByRole("button", { name: "Delete draft" }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
    expect(onCancel).not.toHaveBeenCalled();
  });

  it("cancels with Escape or Cancel", async () => {
    const user = userEvent.setup();
    const { onConfirm, onCancel } = setup();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(2);
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it("shows a refusal and stays open", async () => {
    const user = userEvent.setup();
    setup(vi.fn(async () => Promise.reject(new Error("An approval points at this environment."))));
    await user.click(screen.getByRole("button", { name: "Delete draft" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("An approval points at this environment.");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});
