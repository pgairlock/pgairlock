import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiProvider } from "@/api/context";
import { createFixtureApi } from "@/api/fixtures";
import type { Api } from "@/api/types";
import { ChangeForm } from "./NewChangePage";

function renderForm(api: Api = createFixtureApi("developer"), onRehearsed = vi.fn()) {
  render(
    <ApiProvider api={api}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ChangeForm projectId="1" onRehearsed={onRehearsed} />
      </QueryClientProvider>
    </ApiProvider>,
  );
  return { api, onRehearsed };
}

describe("new change request form", () => {
  it("creates, lints, shows the findings, then rehearses and hands over to the proof page", async () => {
    const user = userEvent.setup();
    const { api, onRehearsed } = renderForm();
    await user.type(screen.getByLabelText("Title"), "Index orders.customer_id");
    await user.type(screen.getByLabelText("Forward migration (SQL)"), "CREATE INDEX orders_customer_idx ON orders (customer_id);");
    expect(screen.getByText("Runs in a transaction")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Create and lint" }));

    expect(await screen.findByRole("heading", { level: 2, name: "Lint findings" })).toBeInTheDocument();
    expect(screen.getByText("CREATE INDEX without CONCURRENTLY blocks writes", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("PGA001", { exact: false })).toBeInTheDocument();
    const created = (await api.listChanges()).find((c) => c.request.title === "Index orders.customer_id");
    expect(created?.request.status).toBe("linted");

    await user.click(screen.getByRole("button", { name: "Rehearse on a clone" }));
    await waitFor(() => expect(onRehearsed).toHaveBeenCalledWith(created!.request.id));
  });

  it("shows rehearsal progress while it runs", async () => {
    const user = userEvent.setup();
    const base = createFixtureApi("developer");
    let finish!: () => void;
    const api: Api = {
      ...base,
      rehearse: (id, v) => new Promise((resolve) => (finish = () => void base.rehearse(id, v).then(resolve))),
    };
    renderForm(api);
    await user.type(screen.getByLabelText("Title"), "Slow");
    await user.type(screen.getByLabelText("Forward migration (SQL)"), "SELECT 1;");
    await user.click(screen.getByRole("button", { name: "Create and lint" }));
    expect(await screen.findByText("No lint findings.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Rehearse on a clone" }));
    expect(await screen.findByRole("status")).toHaveTextContent(/Rehearsing CR-\d+ on a clone/);
    expect(screen.getByRole("button", { name: "Rehearse on a clone" })).toHaveAttribute("aria-disabled", "true");
    finish();
  });

  it("infers a non-transactional file from the directive", async () => {
    const user = userEvent.setup();
    renderForm();
    await user.type(screen.getByLabelText("Forward migration (SQL)"), "-- pgairlock:no-transaction\nCREATE INDEX CONCURRENTLY i ON t (c);");
    expect(screen.getByText("Runs outside a transaction (-- pgairlock:no-transaction)")).toBeInTheDocument();
  });

  it("loads the forward and undo files from the file picker and sends both", async () => {
    const user = userEvent.setup();
    const base = createFixtureApi("developer");
    const createChange = vi.fn(base.createChange);
    renderForm({ ...base, createChange });
    await user.type(screen.getByLabelText("Title"), "Add note");
    await user.upload(screen.getByLabelText("Load forward file"), new File(["ALTER TABLE orders ADD COLUMN note text;"], "V7__note.sql", { type: "text/plain" }));
    await user.upload(screen.getByLabelText("Load undo file"), new File(["ALTER TABLE orders DROP COLUMN note;"], "U7__note.sql", { type: "text/plain" }));
    expect(await screen.findByDisplayValue("ALTER TABLE orders ADD COLUMN note text;")).toBeInTheDocument();
    expect(screen.getByLabelText("Forward file name")).toHaveValue("V7__note.sql");
    await user.click(screen.getByRole("button", { name: "Create and lint" }));
    await waitFor(() => expect(createChange).toHaveBeenCalled());
    expect(createChange.mock.calls[0]![1]).toEqual({
      title: "Add note",
      files: [
        { kind: "V", name: "V7__note.sql", sql: "ALTER TABLE orders ADD COLUMN note text;", transactional: true },
        { kind: "U", name: "U7__note.sql", sql: "ALTER TABLE orders DROP COLUMN note;", transactional: true },
      ],
    });
  });

  it("requires the forward SQL (negative)", async () => {
    const user = userEvent.setup();
    const base = createFixtureApi("developer");
    const createChange = vi.fn(base.createChange);
    renderForm({ ...base, createChange });
    await user.type(screen.getByLabelText("Title"), "Empty");
    await user.click(screen.getByRole("button", { name: "Create and lint" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The forward migration needs SQL.");
    expect(createChange).not.toHaveBeenCalled();
  });

  it("shows a server refusal", async () => {
    const user = userEvent.setup();
    const base = createFixtureApi("developer");
    renderForm({ ...base, createChange: () => Promise.reject(new Error("file name and sql are required")) });
    await user.type(screen.getByLabelText("Forward migration (SQL)"), "SELECT 1;");
    await user.click(screen.getByRole("button", { name: "Create and lint" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("file name and sql are required");
  });

  it("sends the intent", async () => {
    const user = userEvent.setup();
    const base = createFixtureApi("developer");
    const createChange = vi.fn(base.createChange);
    renderForm({ ...base, createChange });
    await user.type(screen.getByLabelText("Title"), "Add note");
    await user.type(screen.getByLabelText("Intent (optional)"), "Support agents asked for order notes.");
    await user.type(screen.getByLabelText("Forward migration (SQL)"), "ALTER TABLE orders ADD COLUMN note text;");
    await user.click(screen.getByRole("button", { name: "Create and lint" }));
    await waitFor(() => expect(createChange).toHaveBeenCalled());
    expect(createChange.mock.calls[0]![1]).toMatchObject({ title: "Add note", intent: "Support agents asked for order notes." });
  });
});

describe("editing a draft", () => {
  it("saves a changed title and intent, then the files, then lints", async () => {
    const user = userEvent.setup();
    const base = createFixtureApi("developer");
    const c = await base.createChange("1", { title: "Old", intent: "", files: [{ kind: "V", name: "V9.sql", sql: "SELECT 1;", transactional: true }] });
    const updateChange = vi.fn(base.updateChange);
    const editChange = vi.fn(base.editChange);
    const api: Api = { ...base, updateChange, editChange };
    render(
      <ApiProvider api={api}>
        <QueryClientProvider client={new QueryClient()}>
          <ChangeForm projectId="1" onRehearsed={vi.fn()} edit={{ id: c.id, version: c.version, title: "Old", intent: "", files: [{ kind: "V", name: "V9.sql", sql: "SELECT 1;", transactional: true }] }} />
        </QueryClientProvider>
      </ApiProvider>,
    );
    await user.clear(screen.getByLabelText("Title"));
    await user.type(screen.getByLabelText("Title"), "New");
    await user.type(screen.getByLabelText("Intent (optional)"), "Because.");
    await user.click(screen.getByRole("button", { name: "Save and lint" }));
    expect(await screen.findByRole("heading", { level: 2, name: "Lint findings" })).toBeInTheDocument();
    expect(updateChange).toHaveBeenCalledWith(c.id, c.version, { title: "New", intent: "Because." });
    expect(editChange.mock.calls[0]![1]).toBe(c.version + 1);
  });
});
