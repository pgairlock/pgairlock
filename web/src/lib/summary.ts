import type { Proof } from "@/schema";

export interface SummaryLine {
  text: string;
  evidence: string[];
}

/** One-glance reasons for the verdict, taken from the proof's own statuses (the verdict is computed server-side). */
export function verdictReasons(proof: Proof): SummaryLine[] {
  const lines: SummaryLine[] = [];
  for (const t of proof.trials) {
    if (!t.migration_completed) {
      lines.push({ text: `Migration did not complete in the ${t.kind} trial${t.migration_error ? `: ${t.migration_error}` : ""}`, evidence: [] });
    }
  }
  for (const i of proof.invariants.filter((i) => i.required && i.status === "broken")) {
    lines.push({ text: `Broken: ${i.id}`, evidence: i.evidence });
  }
  for (const i of proof.invariants.filter((i) => i.required && i.status === "unobserved")) {
    lines.push({ text: `Unobserved: ${i.id}`, evidence: i.evidence });
  }
  for (const a of proof.attacks.filter((a) => a.status !== "held")) {
    lines.push({ text: `${a.id} ${a.status === "broke" ? "broke" : "was inconclusive for"} ${a.invariant}`, evidence: a.evidence });
  }
  const errors = proof.observations.filter((o) => o.error).map((o) => o.id);
  if (errors.length) lines.push({ text: `${errors.length} probe error(s): evidence incomplete`, evidence: errors });
  if (lines.length === 0) {
    const held = proof.invariants.filter((i) => i.required).length;
    lines.push({ text: `All ${held} required invariant(s) held; all attacks held`, evidence: [] });
  }
  return lines;
}
