import { displayText } from "@/lib/display";
import { formatLockWait, formatMs, formatTotal, largestMeasure, lockStall, type LockStall } from "@/lib/summary";
import type { Invariant, Observation, Proof } from "@/schema";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { InvariantStatusBadge } from "./StatusBadge";
import { EvidenceLinks } from "./EvidenceLinks";

interface RowProps {
  invariant: Invariant;
  observations: Observation[];
  /** The proof's evaluation: absent means stall budgets judge total latency. */
  evaluation?: Proof["evaluation"];
}

/** "lock wait 0–9.2 ms, total 350 ms": the judged bounds first, the total latency muted because it is not budgeted. */
function LockMeasured({ waits, totals }: LockStall) {
  const shown = waits.filter((o) => !o.error).map(formatLockWait);
  if (shown.length === 0 && totals.length === 0) return <>—</>;
  return (
    <>
      {shown.join(", ")}
      {totals.map((m, i) => (
        <span key={i} className="text-muted-foreground">
          {(i > 0 || shown.length > 0) && ", "}
          {m.lower_bound ? (
            <>
              <span aria-hidden="true">{formatTotal(m)}</span>
              <span className="sr-only">total at least {formatTotal({ ...m, lower_bound: false }).replace(/^total /, "")} (lower bound)</span>
            </>
          ) : (
            formatTotal(m)
          )}
        </span>
      ))}
    </>
  );
}

/** The largest value the budget is compared to, held or not, so the margin is visible. */
function Measured({ invariant, observations, evaluation }: RowProps) {
  const lock = lockStall(evaluation, observations, invariant);
  if (lock) return <LockMeasured {...lock} />;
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

export function InvariantRow({ invariant, observations, evaluation }: RowProps) {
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
        <Measured invariant={invariant} observations={observations} evaluation={evaluation} />
      </TableCell>
      <TableCell>
        <EvidenceLinks ids={invariant.evidence} />
      </TableCell>
    </TableRow>
  );
}

export function InvariantTable({ invariants, ...rest }: { invariants: Invariant[] } & Omit<RowProps, "invariant">) {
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
          <InvariantRow key={i.id} invariant={i} {...rest} />
        ))}
      </TableBody>
    </Table>
  );
}
