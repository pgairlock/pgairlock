import { displayText } from "@/lib/display";
import { formatMs, largestMeasure } from "@/lib/summary";
import type { Invariant, Observation } from "@/schema";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { InvariantStatusBadge } from "./StatusBadge";
import { EvidenceLinks } from "./EvidenceLinks";

/** The largest value the budget is compared to, held or not, so the margin is visible. */
function Measured({ invariant, observations }: { invariant: Invariant; observations: Observation[] }) {
  const m = largestMeasure(observations, invariant);
  if (!m) return <>—</>;
  if (m.lower_bound) {
    const plain = formatMs({ ...m, lower_bound: false });
    return (
      <>
        <span aria-hidden="true">{formatMs(m)}</span>
        <span className="sr-only">at least {plain} (lower bound)</span>
      </>
    );
  }
  return <>{formatMs(m)}</>;
}

export function InvariantRow({ invariant, observations }: { invariant: Invariant; observations: Observation[] }) {
  return (
    <TableRow>
      <TableCell>
        <InvariantStatusBadge status={invariant.status} />
      </TableCell>
      <TableCell className="font-mono text-xs break-all">{displayText(invariant.id)}</TableCell>
      <TableCell>{invariant.required ? "Required" : "Optional"}</TableCell>
      <TableCell className="font-mono tabular-nums">
        {invariant.budget_ms !== undefined ? `${invariant.budget_ms} ms` : "—"}
      </TableCell>
      <TableCell className="font-mono tabular-nums">
        <Measured invariant={invariant} observations={observations} />
      </TableCell>
      <TableCell>
        <EvidenceLinks ids={invariant.evidence} />
      </TableCell>
    </TableRow>
  );
}

export function InvariantTable({ invariants, observations }: { invariants: Invariant[]; observations: Observation[] }) {
  return (
    <Table>
      <TableCaption>Invariants</TableCaption>
      <TableHeader>
        <TableRow>
          <TableHead>Status</TableHead>
          <TableHead>Invariant</TableHead>
          <TableHead>Required</TableHead>
          <TableHead>Budget</TableHead>
          <TableHead>Measured</TableHead>
          <TableHead>Evidence</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {invariants.map((i) => (
          <InvariantRow key={i.id} invariant={i} observations={observations} />
        ))}
      </TableBody>
    </Table>
  );
}
