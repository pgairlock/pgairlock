// Cross-surface parity (issue #21): the console must show the same verdict, invariant statuses and
// measured numbers as the Markdown comment and the SARIF log. The expected summaries are shared with
// the Go suite (pkg/proof/render/parity_test.go), which states the rules; they live in
// pkg/proof/render/parity/summary-<verdict>.json. The proofs rendered here are the synced fixtures
// (web/src/fixtures/proof-*.json, byte-equal to schema/examples by sync.test.ts).
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiProvider } from "@/api/context";
import { createFixtureApi, fixtureViewers } from "@/api/fixtures";
import { ProofView } from "./ChangeDetailPage";

interface Summary {
  proof: string;
  verdict: string;
  invariants: { id: string; status: string; budget_ms: number | null }[];
  attacks: { id: string; status: string }[];
  measured: { invariant: string; observation: string; label: string; value: number; lower_bound: boolean; budget_ms: number }[];
  probe_errors: string[];
}

/** One "<label> [≥ ]<n> ms vs budget <m> ms" the console shows; invariant is "" when not named next to it. */
interface Shown {
  invariant: string;
  label: string;
  value: number;
  lower_bound: boolean;
  budget_ms: number;
}

// Plain path joins: under jsdom, URL is the DOM implementation, not Node's.
const repo = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const loadSummary = (verdict: string): Summary =>
  JSON.parse(readFileSync(join(repo, "pkg", "proof", "render", "parity", `summary-${verdict}.json`), "utf8")) as Summary;

const num = (s: string) => Number(s.replace(/,/g, ""));
const measuredRe = /([a-z][a-z ]*?) (≥ )?([0-9][0-9,.]*) ms vs budget ([0-9][0-9,]*) ms/g;
const namedRe = /^(?:Broken|Unobserved): (\S+)/;
// The Measured cell: "[≥ ]<n> ms", then (for a lower bound) the screen-reader text.
const measuredCellRe = /^(≥ )?([0-9][0-9,.]*) ms(?:at least |$)/;

const cases = [
  ["red", "CR-1"],
  ["amber", "CR-2"],
  ["green", "CR-3"],
] as const;

async function renderProof(id: string) {
  const api = createFixtureApi("dba");
  const detail = await api.getChange(id);
  render(
    <ApiProvider api={api}>
      <QueryClientProvider client={new QueryClient()}>
        <ProofView detail={detail} viewer={fixtureViewers.dba} />
      </QueryClientProvider>
    </ApiProvider>,
  );
}

function field(s: Summary, name: string) {
  return `console surface disagrees with parity/summary for ${s.proof}: field ${name}`;
}

describe("console parity with the Markdown and SARIF renders", () => {
  it.each(cases)("%s proof (%s)", async (verdict, id) => {
    const s = loadSummary(verdict);
    await renderProof(id);

    // Verdict: every verdict badge on the page (summary box, decision panel) names the same verdict.
    const verdicts = new Set(
      screen.getAllByLabelText(/^Verdict: /).map((el) => /^Verdict: (\w+)/.exec(el.getAttribute("aria-label") ?? "")![1]!.toLowerCase()),
    );
    expect([...verdicts], field(s, "verdict")).toEqual([s.verdict]);

    // Invariants table: status, id and budget per row, in proof order; the Measured column shows the
    // largest value of the invariant's own probe and subject, held or not.
    const shown: Shown[] = [];
    const invTable = screen.getByRole("table", { name: "Invariants" });
    const invRows = within(invTable)
      .getAllByRole("row")
      .slice(1)
      .map((row) => {
        const cells = within(row).getAllByRole("cell").map((c) => c.textContent ?? "");
        const budget = cells[3] === "—" ? "none" : String(num(cells[3]!.replace(/ ms$/, "")));
        const measured = cells[4] ?? "";
        if (measured !== "—") {
          const m = measuredCellRe.exec(measured);
          expect(m && budget !== "none", `${field(s, `invariants[${cells[1]}].measured`)}: ${JSON.stringify(measured)}`).toBeTruthy();
          shown.push({
            invariant: cells[1]!,
            label: cells[1]!.split(".")[0]!.replace(/_budget$/, "").replace(/_/g, " "),
            value: num(m![2]!),
            lower_bound: m![1] !== undefined,
            budget_ms: Number(budget),
          });
        }
        return `${cells[1]}=${cells[0]!.toLowerCase()}/budget:${budget}`;
      });
    expect(invRows, field(s, "invariants")).toEqual(s.invariants.map((i) => `${i.id}=${i.status}/budget:${i.budget_ms ?? "none"}`));

    // Attack cards: id and status badge.
    const attacksSection = screen.getByRole("region", { name: "Attacks" });
    const attacks = within(attacksSection)
      .queryAllByRole("heading", { level: 3 })
      .map((h) => {
        const badge = h.parentElement?.parentElement?.querySelector("[data-tone]");
        return `${h.textContent}=${(badge?.textContent ?? "no status").toLowerCase()}`;
      });
    expect(attacks, field(s, "attacks")).toEqual(s.attacks.map((a) => `${a.id}=${a.status}`));

    // Measured numbers and probe errors from the verdict reasons.
    const box = screen.getAllByLabelText(/^Verdict: /)[0]!.closest("div")!;
    const reasons = within(box).getAllByRole("listitem");
    const probeErrors: string[] = [];
    for (const li of reasons) {
      const text = li.textContent ?? "";
      const invariant = namedRe.exec(text)?.[1] ?? "";
      for (const m of text.matchAll(measuredRe)) {
        shown.push({ invariant, label: m[1]!, value: num(m[3]!), lower_bound: m[2] !== undefined, budget_ms: num(m[4]!) });
      }
      if (/probe error\(s\)/.test(text)) {
        probeErrors.push(...within(li).getAllByRole("link").map((a) => a.textContent ?? ""));
      }
    }
    const same = (m: Shown, e: Summary["measured"][number]) =>
      (m.invariant === "" || m.invariant === e.invariant) &&
      m.label === e.label &&
      m.value === e.value &&
      m.lower_bound === e.lower_bound &&
      m.budget_ms === e.budget_ms;
    for (const m of shown) {
      expect(s.measured.some((e) => same(m, e)), `${field(s, "measured")}: shows ${JSON.stringify(m)}, not in summary.measured`).toBe(true);
    }
    // Every invariant's largest entry is shown, held ones included.
    const largest = s.measured.filter((e) => !s.measured.some((o) => o.invariant === e.invariant && o.value > e.value));
    for (const e of largest) {
      expect(shown.some((m) => same(m, e)), `${field(s, `measured[${e.observation}]`)}: not shown, want ${JSON.stringify(e)}`).toBe(true);
    }
    expect(probeErrors, field(s, "probe_errors")).toEqual(s.probe_errors);
  });
});
