import { displayText } from "@/lib/display";
/** Links to observation rows (anchors `obs-O-n` in ObservationTable). */
export function EvidenceLinks({ ids }: { ids: string[] }) {
  if (ids.length === 0) return <span className="text-muted-foreground">no evidence</span>;
  return (
    <span className="inline-flex flex-wrap gap-1">
      {ids.map((id) => (
        <a
          key={id}
          href={`#obs-${id}`}
          className="font-mono text-xs text-primary underline underline-offset-2"
          aria-label={displayText(`Observation ${id}`)}
        >
          {displayText(id)}
        </a>
      ))}
    </span>
  );
}
