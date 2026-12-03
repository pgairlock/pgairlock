// The console shows a lock_wait/v1 proof with the numbers and wording of the Markdown comment.
// pkg/proof/render/parity/lock-wait.json is shared with the Go suite (lockwait_parity_test.go), so a
// change in either renderer fails its own test. The console links observations next to the text
// instead of naming them in it, so " (O-n)" is removed from the expected strings.
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiProvider } from "@/api/context";
import { createFixtureApi, fixtureViewers } from "@/api/fixtures";
import type { Invariant, Observation, Proof } from "@/schema";
import { ProofView } from "./ChangeDetailPage";

interface Expected {
  invariant: string;
  note: string;
  cases: { name: string; status: Invariant["status"]; set: Record<string, Partial<Observation>>; measured: string; concern: string }[];
}

const repo = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const read = <T,>(...path: string[]) => JSON.parse(readFileSync(join(repo, ...path), "utf8")) as T;
const want = read<Expected>("pkg", "proof", "render", "parity", "lock-wait.json");
const withoutIds = (s: string) => s.replace(/ \(O-\d+\)/g, "");

async function renderProof(proof: Proof) {
  const api = createFixtureApi("dba");
  const detail = { ...(await api.getChange("CR-3")), proof };
  render(
    <ApiProvider api={api}>
      <QueryClientProvider client={new QueryClient()}>
        <ProofView detail={detail} viewer={fixtureViewers.dba} />
      </QueryClientProvider>
    </ApiProvider>,
  );
}

/** Text as seen on screen: without the parts meant for screen readers only. */
function visibleText(el: HTMLElement): string {
  const copy = el.cloneNode(true) as HTMLElement;
  copy.querySelectorAll(".sr-only").forEach((e) => e.remove());
  return copy.textContent ?? "";
}

const measuredCell = () => {
  const row = within(screen.getByRole("table", { name: "Invariants" })).getAllByRole("row")[1]!;
  return within(row).getAllByRole("cell")[4]!;
};
const reasons = () =>
  within(screen.getAllByLabelText(/^Verdict: /)[0]!.closest("div")!)
    .getAllByRole("listitem")
    .map((li) => li.textContent ?? "");

describe("lock_wait/v1 parity with the Markdown render", () => {
  it.each(want.cases)("$name", async (c) => {
    const proof = read<Proof>("schema", "examples", "proof-lock-wait.json");
    proof.observations = proof.observations.map((o) => ({ ...o, ...c.set[o.id] }));
    proof.invariants[0]!.status = c.status;
    await renderProof(proof);

    expect(visibleText(measuredCell())).toBe(withoutIds(c.measured));
    expect(screen.getByText(want.note)).toBeInTheDocument();
    const start =
      c.status === "held"
        ? "Held: write lock wait 0–9.2 ms vs budget 200 ms; total 350 ms"
        : `${c.status === "broken" ? "Broken" : "Unobserved"}: ${want.invariant} (${withoutIds(c.concern)})`;
    expect(reasons().some((r) => r.startsWith(start)), `${start}\nin\n${reasons().join("\n")}`).toBe(true);
  });

  it("a proof without the evaluation field is shown by total latency, without the note", async () => {
    const proof = read<Proof>("schema", "examples", "proof-lock-wait.json");
    delete proof.evaluation;
    await renderProof(proof);
    expect(measuredCell().textContent).toBe("350 ms");
    expect(screen.queryByText(want.note)).toBeNull();
    expect(reasons().some((r) => r.startsWith("Held: write stall 350 ms vs budget 200 ms"))).toBe(true);
  });
});
