import type { AttackStatus, ChangeStatus, InvariantStatus, Verdict } from "@/schema";

export type Tone = "red" | "amber" | "green" | "neutral";

/** Status mapping from docs/design-system.md. Every status has a tone and a text label. */
export const verdictStatus: Record<Verdict, { tone: Tone; label: string; long: string }> = {
  red: { tone: "red", label: "Red", long: "Red: do not approve" },
  amber: { tone: "amber", label: "Amber", long: "Amber: incomplete evidence" },
  green: { tone: "green", label: "Green", long: "Green: evidence holds" },
};

export const invariantStatus: Record<InvariantStatus, { tone: Tone; label: string }> = {
  held: { tone: "green", label: "Held" },
  broken: { tone: "red", label: "Broken" },
  unobserved: { tone: "amber", label: "Unobserved" },
};

export const attackStatus: Record<AttackStatus, { tone: Tone; label: string }> = {
  held: { tone: "green", label: "Held" },
  broke: { tone: "red", label: "Broke" },
  inconclusive: { tone: "amber", label: "Inconclusive" },
};

export const changeStatus: Record<ChangeStatus, { tone: Tone; label: string }> = {
  draft: { tone: "neutral", label: "Draft" },
  linted: { tone: "neutral", label: "Linted" },
  rehearsed_red: { tone: "red", label: "Rehearsed: red" },
  rehearsed_amber: { tone: "amber", label: "Rehearsed: amber" },
  rehearsed_green: { tone: "green", label: "Rehearsed: green" },
  approved: { tone: "green", label: "Approved" },
  approved_with_exception: { tone: "amber", label: "Approved with exception" },
  rejected: { tone: "neutral", label: "Rejected" },
  deployed: { tone: "neutral", label: "Deployed" },
  stale: { tone: "neutral", label: "Stale" },
};

export const toneClasses: Record<Tone, string> = {
  red: "border-red-border bg-red-bg text-red-fg",
  amber: "border-amber-border bg-amber-bg text-amber-fg",
  green: "border-green-border bg-green-bg text-green-fg",
  neutral: "border-neutral-border bg-neutral-bg text-neutral-fg",
};
