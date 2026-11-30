import { displayText } from "@/lib/display";
import type { Invariant } from "@/schema";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { InvariantStatusBadge } from "./StatusBadge";
import { EvidenceLinks } from "./EvidenceLinks";

export function InvariantRow({ invariant }: { invariant: Invariant }) {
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
      <TableCell>
        <EvidenceLinks ids={invariant.evidence} />
      </TableCell>
    </TableRow>
  );
}

export function InvariantTable({ invariants }: { invariants: Invariant[] }) {
  return (
    <Table>
      <TableCaption>Invariants</TableCaption>
      <TableHeader>
        <TableRow>
          <TableHead>Status</TableHead>
          <TableHead>Invariant</TableHead>
          <TableHead>Required</TableHead>
          <TableHead>Budget</TableHead>
          <TableHead>Evidence</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {invariants.map((i) => (
          <InvariantRow key={i.id} invariant={i} />
        ))}
      </TableBody>
    </Table>
  );
}
