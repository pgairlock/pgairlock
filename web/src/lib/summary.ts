import type { Invariant, Observation, Proof } from "@/schema";

export interface SummaryLine {
  /** headline: from the verdict; reason: why it is not green; not_verified: required check absent; warning: informational. */
  kind: "headline" | "reason" | "not_verified" | "warning" | "held";
  text: string;
  evidence: string[];
}

const headline: Record<Proof["verdict"], string> = {
  red: "Red: do not approve this change as rehearsed.",
  amber: "Amber: the evidence is incomplete. Approval needs an exception with a reason.",
  green: "Green: the evidence holds on this clone.",
};

const isAttackId = (r: string) => /^(ATK|ADV)-/.test(r);

/** Required checks named by the plan: <kind>.<subject> for each subject of a statement, plus attack ids. */
function requiredChecks(proof: Proof): { invariants: string[]; attacks: string[] } {
  const invariants = new Set<string>();
  const attacks = new Set<string>();
  for (const s of proof.change.statements) {
    for (const r of s.requires) {
      if (isAttackId(r)) attacks.add(r);
      else for (const subject of s.subjects) invariants.add(`${r}.${subject}`);
    }
  }
  return { invariants: [...invariants], attacks: [...attacks] };
}

/** True when observation o is compared to the budget of invariant kind on subject (pkg/proof/render applicable). An empty subject matches any table, as checkBudget does. */
function applies(kind: string, subject: string, o: Observation): boolean {
  if (subject !== "" && o.subject !== subject) return false;
  if (kind === "read_stall_budget") return o.type === "probe_stall_ms" && o.probe === "read";
  if (kind === "write_stall_budget") return o.type === "probe_stall_ms" && o.probe === "write";
  return o.type.endsWith("_ms");
}

export interface Measure {
  /** "write stall" from write_stall_budget. */
  label: string;
  value: number;
  lower_bound: boolean;
  budget_ms: number;
  observation: string;
}

/**
 * The largest measured value the invariant's budget is compared to: cited observations of the
 * invariant's own subject and, for stall budgets, its own probe (read or write), without errors.
 * Null when the invariant has no budget or no such value.
 */
export function largestMeasure(observations: Observation[], inv: Invariant): Measure | null {
  const dot = inv.id.indexOf(".");
  const kind = dot < 0 ? inv.id : inv.id.slice(0, dot);
  const subject = dot < 0 ? "" : inv.id.slice(dot + 1);
  if (inv.budget_ms === undefined || !kind.endsWith("_budget")) return null;
  const obs = observations.filter(
    (o) => inv.evidence.includes(o.id) && applies(kind, subject, o) && typeof o.value === "number" && !o.error,
  );
  if (obs.length === 0) return null;
  const worst = obs.reduce((a, b) => ((b.value as number) > (a.value as number) ? b : a));
  return {
    label: kind.replace(/_budget$/, "").replace(/_/g, " "),
    value: worst.value as number,
    lower_bound: worst.lower_bound,
    budget_ms: inv.budget_ms,
    observation: worst.id,
  };
}

/** "1,580 ms", with "≥ " for a lower bound. */
export const formatMs = (m: Pick<Measure, "value" | "lower_bound">) =>
  `${m.lower_bound ? "≥ " : ""}${m.value.toLocaleString("en-US")} ms`;

/** "write stall 1,580 ms vs budget 200 ms" from largestMeasure, or null when there is none. */
export function measuredVsBudget(proof: Proof, inv: Invariant): string | null {
  const m = largestMeasure(proof.observations, inv);
  return m ? `${m.label} ${formatMs(m)} vs budget ${m.budget_ms.toLocaleString("en-US")} ms` : null;
}

/**
 * One-glance reasons for the verdict. The headline always comes from proof.verdict (computed by code
 * server-side); an all-clear line appears only for a green proof that covers every required check.
 */
export function verdictReasons(proof: Proof): SummaryLine[] {
  const lines: SummaryLine[] = [{ kind: "headline", text: headline[proof.verdict], evidence: [] }];
  const withMeasure = (i: Invariant) => {
    const m = measuredVsBudget(proof, i);
    return m ? ` (${m})` : "";
  };

  for (const t of proof.trials) {
    if (!t.migration_completed) {
      lines.push({
        kind: "reason",
        text: `Migration did not complete in the ${t.kind} trial${t.migration_error ? `: ${t.migration_error}` : ""}`,
        evidence: [],
      });
    }
  }
  for (const i of proof.invariants.filter((i) => i.required && i.status === "broken")) {
    lines.push({ kind: "reason", text: `Broken: ${i.id}${withMeasure(i)}`, evidence: i.evidence });
  }
  for (const i of proof.invariants.filter((i) => i.required && i.status === "unobserved")) {
    lines.push({ kind: "reason", text: `Unobserved: ${i.id}${withMeasure(i)}`, evidence: i.evidence });
  }
  for (const a of proof.attacks.filter((a) => a.status !== "held")) {
    lines.push({
      kind: "reason",
      text: `${a.id} ${a.status === "broke" ? "broke" : "was inconclusive for"} ${a.invariant}`,
      evidence: a.evidence,
    });
  }
  const errors = proof.observations.filter((o) => o.error).map((o) => o.id);
  if (errors.length) lines.push({ kind: "reason", text: `${errors.length} probe error(s): evidence incomplete`, evidence: errors });

  const req = requiredChecks(proof);
  const presentInv = new Set(proof.invariants.filter((i) => i.required).map((i) => i.id));
  const presentAtk = new Set(proof.attacks.map((a) => a.id));
  const missing = [...req.invariants.filter((id) => !presentInv.has(id)), ...req.attacks.filter((id) => !presentAtk.has(id))];
  for (const id of missing) lines.push({ kind: "not_verified", text: `Not verified: ${id}`, evidence: [] });

  for (const i of proof.invariants.filter((i) => !i.required && i.status === "broken")) {
    lines.push({ kind: "warning", text: `Warning (optional invariant broken): ${i.id}`, evidence: i.evidence });
  }

  const blocking = lines.some((l) => l.kind === "reason" || l.kind === "not_verified");
  if (proof.verdict === "green" && !blocking) {
    const nInv = proof.invariants.filter((i) => i.required).length;
    lines.push({
      kind: "held",
      text: `All ${nInv} required invariant(s) and ${req.attacks.length} required attack(s) held`,
      evidence: [],
    });
    for (const i of proof.invariants.filter((i) => i.required && i.status === "held")) {
      const m = measuredVsBudget(proof, i);
      if (m) lines.push({ kind: "held", text: `Held: ${m}`, evidence: i.evidence });
    }
  }
  return lines;
}
