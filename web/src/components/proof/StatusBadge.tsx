import { displayText } from "@/lib/display";
import { CircleCheck, CircleDashed, OctagonX, TriangleAlert, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  attackStatus,
  changeStatus,
  invariantStatus,
  toneClasses,
  verdictStatus,
  type Tone,
} from "@/lib/status";
import type { AttackStatus, ChangeStatus, InvariantStatus, Verdict } from "@/schema";

export const toneIcon: Record<Tone, LucideIcon> = {
  red: OctagonX,
  amber: TriangleAlert,
  green: CircleCheck,
  neutral: CircleDashed,
};

interface StatusBadgeProps {
  tone: Tone;
  label: string;
  /** Accessible name; defaults to the visible label. */
  ariaLabel?: string;
  size?: "sm" | "lg";
  className?: string;
}

/** Color + icon + text label, never color alone. */
export function StatusBadge({ tone, label, ariaLabel, size = "sm", className }: StatusBadgeProps) {
  const Icon = toneIcon[tone];
  return (
    <span
      data-tone={tone}
      aria-label={displayText(ariaLabel)}
      className={cn(
        "inline-flex items-center gap-1.5 rounded-sm border font-medium whitespace-nowrap",
        size === "lg" ? "px-3 py-1.5 text-lg" : "px-2 py-0.5 text-xs",
        toneClasses[tone],
        className,
      )}
    >
      <Icon aria-hidden="true" className={size === "lg" ? "size-5" : "size-3.5"} />
      <span>{displayText(label)}</span>
    </span>
  );
}

export function VerdictBadge({ verdict, size = "sm" }: { verdict: Verdict; size?: "sm" | "lg" }) {
  const s = verdictStatus[verdict];
  return (
    <StatusBadge
      tone={s.tone}
      label={size === "lg" ? s.long : s.label}
      ariaLabel={`Verdict: ${s.long}`}
      size={size}
    />
  );
}

export function InvariantStatusBadge({ status }: { status: InvariantStatus }) {
  const s = invariantStatus[status];
  return <StatusBadge tone={s.tone} label={s.label} />;
}

export function AttackStatusBadge({ status }: { status: AttackStatus }) {
  const s = attackStatus[status];
  return <StatusBadge tone={s.tone} label={s.label} />;
}

export function ChangeStatusBadge({ status }: { status: ChangeStatus }) {
  const s = changeStatus[status];
  return <StatusBadge tone={s.tone} label={s.label} />;
}
