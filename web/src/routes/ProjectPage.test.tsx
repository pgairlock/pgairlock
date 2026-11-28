import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiProvider } from "@/api/context";
import { createFixtureApi, type FixtureViewerKey } from "@/api/fixtures";
import type { Api } from "@/api/types";
import { ProjectPage } from "./ProjectPage";

function renderPage(viewer: FixtureViewerKey, api: Api = createFixtureApi(viewer)) {
  render(
    <ApiProvider api={api}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ProjectPage projectId="1" />
      </QueryClientProvider>
    </ApiProvider>,
  );
  return api;
}

describe("project page: connections", () => {
  it("shows connections with the DSN masked", async () => {
    renderPage("developer");
    const table = await screen.findByRole("table", { name: "Connections (DSN masked)" });
    expect(within(table).getByText("postgres://postgres:***@127.0.0.1:55432/postgres")).toBeInTheDocument();
  });

  it("a developer cannot add a connection and sees why (negative)", async () => {
    renderPage("developer");
    const add = await screen.findByRole("button", { name: "Add connection" });
    expect(add).toHaveAttribute("aria-disabled", "true");
    expect(add).toHaveAccessibleDescription("Only a DBA of this team can add or change connections.");
  });

  it("a DBA adds a connection; the secret is never shown", async () => {
    const user = userEvent.setup();
    renderPage("dba");
    await screen.findByRole("table", { name: "Connections (DSN masked)" });
    await user.type(screen.getByLabelText("Environment name"), "production");
    await user.selectOptions(screen.getByLabelText("Kind"), "other");
    await user.type(screen.getByLabelText("DSN"), "postgres://app:s3cret@db.internal:5432/app");
    await user.click(screen.getByRole("button", { name: "Add connection" }));
    const table = screen.getByRole("table", { name: "Connections (DSN masked)" });
    expect(await within(table).findByText("postgres://app:***@db.internal:5432/app")).toBeInTheDocument();
    expect(screen.queryByText(/s3cret/)).not.toBeInTheDocument();
    expect(screen.getByLabelText("DSN")).toHaveValue("");
  });
});

describe("project page: lock budgets", () => {
  it("a developer sees budgets but cannot change them (negative)", async () => {
    renderPage("developer");
    const table = await screen.findByRole("table", { name: "Lock budgets" });
    expect(within(table).getByRole("cell", { name: "write_stall_budget.public.customer_interactions" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Set budget" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("button", { name: "Set budget" })).toHaveAccessibleDescription("Only a DBA of this team can set lock budgets.");
  });

  it("a DBA changes a budget and rehearsed changes of the project become stale", async () => {
    const user = userEvent.setup();
    renderPage("dba");
    const changes = await screen.findByRole("table", { name: "Change requests of this project" });
    expect(within(changes).getAllByText("Rehearsed: green").length).toBeGreaterThan(0);
    const input = screen.getByLabelText("Budget for write_stall_budget.public.customer_interactions (ms)");
    await user.clear(input);
    await user.type(input, "500");
    await user.click(screen.getByRole("button", { name: "Save budget for write_stall_budget.public.customer_interactions" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Budget saved. Proofs of this project are now stale.");
    await waitFor(() => expect(within(changes).queryByText("Rehearsed: green")).not.toBeInTheDocument());
    expect(within(changes).getAllByText("Stale").length).toBe(3);
  });

  it("a DBA adds a budget for a table", async () => {
    const user = userEvent.setup();
    renderPage("dba");
    await screen.findByRole("table", { name: "Lock budgets" });
    await user.selectOptions(screen.getByLabelText("Invariant"), "read_stall_budget");
    await user.type(screen.getByLabelText("Table"), "public.orders");
    await user.type(screen.getByLabelText("Budget (ms)"), "150");
    await user.click(screen.getByRole("button", { name: "Set budget" }));
    const table = screen.getByRole("table", { name: "Lock budgets" });
    expect(await within(table).findByRole("cell", { name: "read_stall_budget.public.orders" })).toBeInTheDocument();
  });
});

describe("project page: change requests", () => {
  it("offers a new change request and edit for drafts the viewer may edit", async () => {
    const user = userEvent.setup();
    const api = createFixtureApi("developer");
    await api.createChange("1", { title: "My draft", files: [{ kind: "V", name: "V9__x.sql", sql: "SELECT 1;", transactional: true }] });
    renderPage("developer", api);
    expect(await screen.findByRole("link", { name: "New change request" })).toHaveAttribute("href", "/console/projects/1/changes/new");
    const changes = await screen.findByRole("table", { name: "Change requests of this project" });
    const row = within(changes).getByRole("row", { name: /My draft/ });
    expect(within(row).getByRole("link", { name: /^Edit CR-\d+$/ })).toBeInTheDocument();
    const rehearsed = within(changes).getByRole("row", { name: /concurrently/ });
    expect(within(rehearsed).queryByRole("link", { name: /^Edit/ })).not.toBeInTheDocument();
    expect(within(rehearsed).getByText("Only draft change requests can be edited here. This one is rehearsed green.")).toBeInTheDocument();
    void user;
  });
});

describe("project page: deletes and edits with confirmation", () => {
  it("the author deletes a draft after confirming; cancel keeps it", async () => {
    const user = userEvent.setup();
    const api = createFixtureApi("developer");
    const c = await api.createChange("1", { title: "Throwaway", files: [{ kind: "V", name: "V9.sql", sql: "SELECT 1;", transactional: true }] });
    renderPage("developer", api);
    const changes = await screen.findByRole("table", { name: "Change requests of this project" });
    await user.click(within(changes).getByRole("button", { name: `Delete ${c.id}` }));
    await user.click(within(screen.getByRole("dialog", { name: `Delete ${c.id}?` })).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(within(changes).getByText("Throwaway", { exact: false })).toBeInTheDocument();

    await user.click(within(changes).getByRole("button", { name: `Delete ${c.id}` }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete draft" }));
    await waitFor(() => expect(within(changes).queryByText("Throwaway", { exact: false })).not.toBeInTheDocument());
    expect((await api.listChanges()).some((x) => x.request.id === c.id)).toBe(false);
  });

  it("a rehearsed change cannot be deleted and says why (negative)", async () => {
    renderPage("dba");
    const changes = await screen.findByRole("table", { name: "Change requests of this project" });
    const row = within(changes).getByRole("row", { name: /concurrently/ });
    const del = within(row).getByRole("button", { name: "Delete CR-3" });
    expect(del).toHaveAttribute("aria-disabled", "true");
    expect(del).toHaveAccessibleDescription("Only draft change requests can be deleted. This one is rehearsed green.");
  });

  it("a DBA edits a connection; the new secret is never shown", async () => {
    const user = userEvent.setup();
    renderPage("dba");
    const table = await screen.findByRole("table", { name: "Connections (DSN masked)" });
    await user.click(within(table).getByRole("button", { name: "Edit connection lab target (127.0.0.1:55432)" }));
    const dialog = screen.getByRole("dialog", { name: "Edit connection lab target (127.0.0.1:55432)" });
    await user.clear(within(dialog).getByLabelText("Environment name"));
    await user.type(within(dialog).getByLabelText("Environment name"), "lab");
    await user.type(within(dialog).getByLabelText("New DSN (leave empty to keep the current one)"), "postgres://lab:n3w@127.0.0.1:55432/lab");
    await user.click(within(dialog).getByRole("button", { name: "Save connection" }));
    expect(await within(table).findByText("postgres://lab:***@127.0.0.1:55432/lab")).toBeInTheDocument();
    expect(within(table).getByRole("cell", { name: "lab" })).toBeInTheDocument();
    expect(screen.queryByText(/n3w/)).not.toBeInTheDocument();
  });

  it("a DSN edit revokes live approvals on that environment and says how many", async () => {
    const user = userEvent.setup();
    const api = createFixtureApi("dba");
    const cr3 = await api.getChange("CR-3");
    const res = await api.decide({ action: "approve", change_id: "CR-3", proof_digest: cr3.proof!.proof_digest, manifest_sha: cr3.proof!.manifest_sha,
      environment_id: "env-lab-target", expected_version: cr3.version });
    expect(res.ok).toBe(true);
    renderPage("dba", api);
    const table = await screen.findByRole("table", { name: "Connections (DSN masked)" });
    const name = "lab target (127.0.0.1:55432)";

    await user.click(within(table).getByRole("button", { name: `Edit connection ${name}` }));
    let dialog = screen.getByRole("dialog", { name: `Edit connection ${name}` });
    await user.clear(within(dialog).getByLabelText("Environment name"));
    await user.type(within(dialog).getByLabelText("Environment name"), "lab");
    await user.click(within(dialog).getByRole("button", { name: "Save connection" }));
    expect(await screen.findByRole("status")).toHaveTextContent(/^Connection saved\.$/);
    expect((await api.getChange("CR-3")).request.status).toBe("approved");

    await user.click(within(table).getByRole("button", { name: "Edit connection lab" }));
    dialog = screen.getByRole("dialog", { name: "Edit connection lab" });
    await user.type(within(dialog).getByLabelText("New DSN (leave empty to keep the current one)"), "postgres://lab:rot@127.0.0.1:55432/lab");
    expect(within(dialog).getByText("A new DSN revokes the live approvals that use this environment.")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Save connection" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Connection saved. 1 approval revoked.");
    expect((await api.getChange("CR-3")).request.status).toBe("stale");
  });

  it("a DBA deletes a connection after confirming", async () => {
    const user = userEvent.setup();
    renderPage("dba");
    const table = await screen.findByRole("table", { name: "Connections (DSN masked)" });
    await user.click(within(table).getByRole("button", { name: "Delete connection lab target (127.0.0.1:55432)" }));
    await user.click(within(screen.getByRole("dialog", { name: "Delete connection lab target (127.0.0.1:55432)?" })).getByRole("button", { name: "Delete connection" }));
    await waitFor(() => expect(within(table).queryByText("lab target (127.0.0.1:55432)")).not.toBeInTheDocument());
  });

  it("a developer cannot edit or delete connections (negative)", async () => {
    renderPage("developer");
    const table = await screen.findByRole("table", { name: "Connections (DSN masked)" });
    for (const name of ["Edit connection lab target (127.0.0.1:55432)", "Delete connection lab target (127.0.0.1:55432)"]) {
      const b = within(table).getByRole("button", { name });
      expect(b).toHaveAttribute("aria-disabled", "true");
      expect(b).toHaveAccessibleDescription("Only a DBA of this team can add or change connections.");
    }
  });

  it("a DBA deletes a budget after confirming; proofs become stale", async () => {
    const user = userEvent.setup();
    renderPage("dba");
    const table = await screen.findByRole("table", { name: "Lock budgets" });
    const inv = "write_stall_budget.public.customer_interactions";
    await user.click(within(table).getByRole("button", { name: `Delete budget for ${inv}` }));
    const dialog = screen.getByRole("dialog", { name: `Delete budget ${inv}?` });
    expect(dialog).toHaveAccessibleDescription("Proofs of this project become stale and must be rehearsed again.");
    await user.click(within(dialog).getByRole("button", { name: "Delete budget" }));
    await waitFor(() => expect(within(table).queryByRole("cell", { name: inv })).not.toBeInTheDocument());
    const changes = screen.getByRole("table", { name: "Change requests of this project" });
    await waitFor(() => expect(within(changes).getAllByText("Stale").length).toBe(3));
  });
});
