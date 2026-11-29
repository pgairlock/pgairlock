import type { ChangeStatus } from "@/schema";
import { cn } from "@/lib/utils";

const steps = ["Draft", "Linted", "Rehearsed", "Decided"] as const;

function stepIndex(status: ChangeStatus): number {
  switch (status) {
    case "draft":
      return 0;
    case "linted":
    case "stale":
      return 1;
    case "rehearsed_red":
    case "rehearsed_amber":
    case "rehearsed_green":
      return 2;
    default:
      return 3;
  }
}

export function StatusTimeline({ status }: { status: ChangeStatus }) {
  const current = stepIndex(status);
  return (
    <ol aria-label="Change request progress" className="flex flex-wrap items-center gap-2 text-xs">
      {steps.map((s, i) => (
        <li
          key={s}
          aria-current={i === current ? "step" : undefined}
          className={cn(
            "rounded-sm border px-2 py-0.5",
            i === current ? "border-foreground font-semibold" : "border-border text-muted-foreground",
          )}
        >
          {i < current ? "✓ " : ""}
          {s}
          {i === current && status === "stale" ? " (stale: re-lint and re-rehearse)" : ""}
        </li>
      ))}
    </ol>
  );
}
