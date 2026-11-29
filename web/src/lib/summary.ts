import type { Invariant, Proof } from "@/schema";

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

/** "write stall 1,580 ms vs budget 200 ms" from the largest cited _ms observation, or null when there is none. */
export function measuredVsBudget(proof: Proof, inv: Invariant): string | null {
  if (inv.budget_ms === undefined) return null;
  const obs = proof.observations.filter(
    (o) => inv.evidence.includes(o.id) && o.type.endsWith("_ms") && o.value !== null && !o.error,
  );
  if (obs.length === 0) return null;
  const worst = obs.reduce((a, b) => ((b.value ?? 0) > (a.value ?? 0) ? b : a));
  const what = inv.id.split(".")[0]!.replace(/_budget$/, "").replace(/_/g, " ");
  const n = (v: number) => v.toLocaleString("en-US");
  return `${what} ${worst.lower_bound ? "≥ " : ""}${n(worst.value!)} ms vs budget ${n(inv.budget_ms)} ms`;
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
