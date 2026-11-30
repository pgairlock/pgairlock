import type { Proof } from "@/schema";
import red from "@/fixtures/proof-red.json";
import amber from "@/fixtures/proof-amber.json";
import green from "@/fixtures/proof-green.json";
import { measuredVsBudget, verdictReasons } from "./summary";

const P = { red: red as unknown as Proof, amber: amber as unknown as Proof, green: green as unknown as Proof };
const allClear = /all .*held|evidence holds/i;
const texts = (p: Proof) => verdictReasons(p).map((l) => l.text);

/** The proof with its invariants, attacks and probe errors omitted: nothing left to list as a failure. */
function stripped(p: Proof): Proof {
  const c = structuredClone(p);
  c.invariants = [];
  c.attacks = [];
  c.observations = c.observations.map(({ error: _e, ...o }) => ({ ...o, value: o.value ?? 0 }));
  c.trials = c.trials.map((t) => ({ ...t, migration_completed: true }));
  return c;
}

describe("verdictReasons headline comes from the verdict", () => {
  it("amber proof with omitted checks never reads as all-clear and lists them as not verified", () => {
    const lines = texts(stripped(P.amber));
    expect(lines[0]).toMatch(/^Amber/);
    expect(lines.join("\n")).not.toMatch(allClear);
    expect(lines).toContain("Not verified: read_stall_budget.public.orders");
    expect(lines).toContain("Not verified: write_stall_budget.public.orders");
    expect(lines).toContain("Not verified: ATK-005a");
  });

  it("red proof never reads as all-clear, even with nothing listed", () => {
    const lines = texts(stripped(P.red));
    expect(lines[0]).toMatch(/^Red/);
    expect(lines.join("\n")).not.toMatch(allClear);
    expect(lines).toContain("Not verified: write_stall_budget.public.customer_interactions");
    expect(lines).toContain("Not verified: ATK-005b");
  });

  it("green proof with a required check missing does not claim all held", () => {
    const p = structuredClone(P.green);
    p.attacks = [];
    const lines = texts(p);
    expect(lines.join("\n")).not.toMatch(/all .*held/i);
    expect(lines).toContain("Not verified: ATK-003");
  });

  it("complete green proof says what held, with measured value next to the budget", () => {
    const lines = texts(P.green);
    expect(lines[0]).toMatch(/^Green/);
    expect(lines).toContain("All 2 required invariant(s) and 1 required attack(s) held");
    expect(lines).toContain("Held: write stall 18 ms vs budget 200 ms");
  });

  it("red proof shows the measured value next to the budget", () => {
    expect(texts(P.red)).toContain(
      "Broken: write_stall_budget.public.customer_interactions (write stall 1,580 ms vs budget 200 ms)",
    );
  });

  it("amber lower bound is shown as at least the measured value", () => {
    expect(texts(P.amber)).toContain("Unobserved: read_stall_budget.public.orders (read stall ≥ 150 ms vs budget 200 ms)");
  });

  it("measures an invariant only by its own probe and subject, taking the largest of those", () => {
    const p = structuredClone(P.red);
    const base = p.observations.find((o) => o.id === "O-7")!;
    p.observations.push(
      { ...base, id: "O-20", probe: "read", value: 9000 }, // read probe: belongs to read_stall_budget
      { ...base, id: "O-21", subject: "public.other", value: 8000 }, // another table
      { ...base, id: "O-22", value: 1700 }, // same probe and table: the largest that applies
      { ...base, id: "O-23", type: "lock_wait_ms", value: 7000 }, // not a probe stall
    );
    p.invariants[0]!.evidence = ["O-7", "O-20", "O-21", "O-22", "O-23"];
    expect(measuredVsBudget(p, p.invariants[0]!)).toBe("write stall 1,700 ms vs budget 200 ms");
    p.invariants[0]!.evidence = ["O-20", "O-21", "O-23"];
    expect(measuredVsBudget(p, p.invariants[0]!)).toBeNull();
  });

  it("an invariant without a subject measures every table, still by its own probe (as checkBudget)", () => {
    const p = structuredClone(P.red);
    const base = p.observations.find((o) => o.id === "O-7")!;
    p.observations.push(
      { ...base, id: "O-20", probe: "read", value: 9000 }, // read probe: never a write stall
      { ...base, id: "O-21", subject: "public.other", value: 1700 }, // another table: applies
    );
    p.invariants[0]!.id = "write_stall_budget";
    p.invariants[0]!.evidence = ["O-7", "O-20", "O-21"];
    expect(measuredVsBudget(p, p.invariants[0]!)).toBe("write stall 1,700 ms vs budget 200 ms");
    p.invariants[0]!.evidence = ["O-20"];
    expect(measuredVsBudget(p, p.invariants[0]!)).toBeNull();
  });

  it("an optional broken invariant is shown as a warning", () => {
    const p = structuredClone(P.green);
    p.invariants.push({ id: "lock_wait_budget.public.x", required: false, status: "broken", evidence: ["O-1"] });
    const line = verdictReasons(p).find((l) => l.text.startsWith("Warning"));
    expect(line).toEqual({ kind: "warning", text: "Warning (optional invariant broken): lock_wait_budget.public.x", evidence: ["O-1"] });
  });
});
