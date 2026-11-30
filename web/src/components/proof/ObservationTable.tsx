import { displayText } from "@/lib/display";
import type { Observation } from "@/schema";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatusBadge } from "./StatusBadge";

function unit(type: string): string {
  return type.endsWith("_ms") ? " ms" : "";
}

/**
 * Formats an observation value. Lower bounds render as "≥ N ms" (the real value is at least N);
 * failed probes render as errors, never as a short stall.
 */
export function ObservationValue({ obs }: { obs: Observation }) {
  if (obs.error) {
    return <StatusBadge tone="amber" label={`Error: ${obs.error}`} />;
  }
  const text = `${obs.value}${unit(obs.type)}`;
  if (obs.lower_bound) {
    return (
      <span className="font-mono tabular-nums">
        <span aria-hidden="true">≥ {displayText(text)}</span>
        <span className="sr-only">at least {displayText(text)} (lower bound)</span>
      </span>
    );
  }
  return <span className="font-mono tabular-nums">{displayText(text)}</span>;
}

export function ObservationTable({ observations }: { observations: Observation[] }) {
  return (
    <Table>
      <TableCaption>Observations</TableCaption>
      <TableHeader>
        <TableRow>
          <TableHead>ID</TableHead>
          <TableHead>Type</TableHead>
          <TableHead>Probe</TableHead>
          <TableHead>Subject</TableHead>
          <TableHead>Value</TableHead>
          <TableHead>Scheduled / started</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {observations.map((o) => (
          <TableRow key={o.id} id={`obs-${o.id}`} className="target:bg-muted">
            <TableCell className="font-mono text-xs">{displayText(o.id)}</TableCell>
            <TableCell className="font-mono text-xs">{displayText(o.type)}</TableCell>
            <TableCell>{displayText(o.probe ?? "—")}</TableCell>
            <TableCell className="font-mono text-xs">{displayText(o.subject)}</TableCell>
            <TableCell>
              <ObservationValue obs={o} />
            </TableCell>
            <TableCell className="text-xs text-muted-foreground">
              <time dateTime={o.scheduled_at}>{displayText(o.scheduled_at)}</time>
              <br />
              <time dateTime={o.started_at}>{displayText(o.started_at)}</time>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
