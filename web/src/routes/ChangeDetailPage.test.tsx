import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiProvider } from "@/api/context";
import { createFixtureApi, fixtureViewers } from "@/api/fixtures";
import { ApiError } from "@/api/http";
import { ChangeDetailPage as NotFoundOr, ProofView } from "./ChangeDetailPage";

async function renderChange(id: string, viewer: keyof typeof fixtureViewers = "dba") {
  const api = createFixtureApi(viewer);
  const detail = await api.getChange(id);
  render(
    <ApiProvider api={api}>
      <QueryClientProvider client={new QueryClient()}>
        <ProofView detail={detail} viewer={fixtureViewers[viewer]} />
      </QueryClientProvider>
    </ApiProvider>,
  );
}

describe("change request detail renders the schema example proofs", () => {
  it.each([
    ["CR-1", "Verdict: Red: do not approve"],
    ["CR-2", "Verdict: Amber: incomplete evidence"],
    ["CR-3", "Verdict: Green: evidence holds"],
  ])("%s shows its verdict, label, plan and sections", async (id, verdictName) => {
    await renderChange(id);
    expect(screen.getAllByLabelText(verdictName).length).toBeGreaterThan(0);
    expect(screen.getByText("Label: evidence from this workload on this clone")).toBeInTheDocument();
    for (const name of ["Plan", "Invariants", "Attacks", "Warnings", "Not checked", "Observations", "Model notes", "Decision"]) {
      expect(screen.getByRole("heading", { level: 2, name })).toBeInTheDocument();
    }
    expect(screen.getByRole("table", { name: "Plan: statements with operation and lock" })).toBeInTheDocument();
  });

  it("red proof lists the broken invariant with its evidence first", async () => {
    await renderChange("CR-1");
    expect(screen.getByText(
        "Broken: write_stall_budget.public.customer_interactions (write stall 1,580 ms vs budget 200 ms)",
        { exact: false },
      )).toBeInTheDocument();
    expect(screen.getByRole("cell", { name: "SHARE" })).toBeInTheDocument();
  });

  it("amber proof shows the lower bound as ≥ 150 ms and the probe error", async () => {
    await renderChange("CR-2");
    const table = screen.getByRole("table", { name: "Observations" });
    expect(within(table).getByRole("row", { name: /^O-1\b/ })).toHaveTextContent("≥ 150 ms");
    expect(within(table).getByRole("row", { name: /^O-3\b/ })).toHaveTextContent("Error: write probe connection reset by peer");
  });

  it("developer viewing an agent-authored green change cannot approve (negative)", async () => {
    await renderChange("CR-3", "developer");
    expect(screen.getByRole("button", { name: "Approve" })).toHaveAttribute("aria-disabled", "true");
  });
});

describe("change request steps on the detail page", () => {
  async function renderWith(api: ReturnType<typeof createFixtureApi>, id: string, viewer: keyof typeof fixtureViewers) {
    const detail = await api.getChange(id);
    render(
      <ApiProvider api={api}>
        <QueryClientProvider client={new QueryClient()}>
          <ProofView detail={detail} viewer={fixtureViewers[viewer]} />
        </QueryClientProvider>
      </ApiProvider>,
    );
  }

  it("a stale proof says so; lint is offered, rehearse explains why not", async () => {
    const api = createFixtureApi("dba");
    await api.setBudget("1", "write_stall_budget.public.customer_interactions", 500);
    await renderWith(api, "CR-3", "dba");
    expect(screen.getByRole("note")).toHaveTextContent("This proof is stale: the change or its inputs changed after it was made. Lint and rehearse again before deciding.");
    expect(screen.getByRole("button", { name: "Lint" })).toHaveAttribute("aria-disabled", "false");
    expect(screen.getByRole("button", { name: "Rehearse on a clone" })).toHaveAccessibleDescription("Lint the change before rehearsing it.");
  });

  it("a draft can be edited by its author; a rehearsed change cannot (negative)", async () => {
    const api = createFixtureApi("developer");
    const c = await api.createChange("1", { title: "Mine", files: [{ kind: "V", name: "V9.sql", sql: "SELECT 1;", transactional: true }] });
    await renderWith(api, c.id, "developer");
    expect(screen.getByRole("link", { name: `Edit ${c.id}` })).toHaveAttribute("href", `/console/changes/${c.id}/edit`);
    cleanup();
    await renderWith(api, "CR-3", "developer");
    expect(screen.queryByRole("link", { name: /^Edit/ })).not.toBeInTheDocument();
  });
});

describe("draft actions on the detail page", () => {
  it("shows the intent and deletes the draft after confirming", async () => {
    const user = userEvent.setup();
    const api = createFixtureApi("developer");
    const c = await api.createChange("1", { title: "Mine", intent: "Faster lookups.", files: [{ kind: "V", name: "V9.sql", sql: "SELECT 1;", transactional: true }] });
    const onDeleted = vi.fn();
    const detail = await api.getChange(c.id);
    render(
      <ApiProvider api={api}>
        <QueryClientProvider client={new QueryClient()}>
          <ProofView detail={detail} viewer={fixtureViewers.developer} onDeleted={onDeleted} />
        </QueryClientProvider>
      </ApiProvider>,
    );
    expect(screen.getByText("Intent: Faster lookups.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: `Delete ${c.id}` }));
    await user.click(within(screen.getByRole("dialog", { name: `Delete ${c.id}?` })).getByRole("button", { name: "Delete draft" }));
    await vi.waitFor(() => expect(onDeleted).toHaveBeenCalledWith("1"));
  });
});

describe("change request that is missing or belongs to another team", () => {
  it("shows a not-found page, not an error with retry", async () => {
    const api = { ...createFixtureApi("developer") };
    api.getChange = () => Promise.reject(new ApiError("not_found", "This change request does not exist or is not visible to you.", 404));
    render(
      <ApiProvider api={api}>
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
          <NotFoundOr id="CR-999" />
        </QueryClientProvider>
      </ApiProvider>,
    );
    expect(await screen.findByRole("heading", { level: 1, name: "Change request not found" })).toBeInTheDocument();
    expect(screen.getByText("This change request does not exist or is not visible to you.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });
});

it("exposes invisible text in change metadata, SQL, notes and errors without mutating evidence", async () => {
  const api = createFixtureApi("dba");
  const detail = await api.getChange("CR-1");
  const raw = "before\u202e\u200b\u0600\x1bafter";
  const safe = "before\\u{202E}\\u{200B}\\u{600}\\u{1B}after";
  detail.request.title = raw;
  detail.request.intent = raw;
  detail.proof!.change.statements[0]!.sql = raw;
  detail.proof!.ai_notes = [{ text: raw, cites: [] }];
  detail.proof!.observations[0]!.error = raw;
  const original = JSON.stringify(detail);
  const { container } = render(
    <ApiProvider api={api}>
      <QueryClientProvider client={new QueryClient()}>
        <ProofView detail={detail} viewer={fixtureViewers.dba} />
      </QueryClientProvider>
    </ApiProvider>,
  );
  expect(container.textContent).not.toMatch(/[\p{Cf}\u001b]/u);
  expect(container.textContent?.split(safe)).toHaveLength(6);
  expect(JSON.stringify(detail)).toBe(original);
});
