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
