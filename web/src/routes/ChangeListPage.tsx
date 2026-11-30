import { displayText } from "@/lib/display";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useApi } from "@/api/context";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ChangeStatusBadge, EmptyState, ErrorState, VerdictBadge } from "@/components/proof";

export function ChangeListPage() {
  const api = useApi();
  const q = useQuery({ queryKey: ["changes"], queryFn: () => api.listChanges() });

  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Change queue</h1>
      {q.isPending && <p className="text-sm text-muted-foreground">Loading…</p>}
      {q.isError && <ErrorState message={String(q.error)} onRetry={() => void q.refetch()} />}
      {q.data && q.data.length === 0 && <EmptyState title="No change requests">Proposed changes appear here.</EmptyState>}
      {q.data && q.data.length > 0 && (
        <Table>
          <TableCaption>Change requests waiting for a decision</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>Change</TableHead>
              <TableHead>Verdict</TableHead>
              <TableHead>Status</TableHead>
              <TableHead>Team / project</TableHead>
              <TableHead>Author</TableHead>
              <TableHead>Updated</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {q.data.map((c) => (
              <TableRow key={c.request.id}>
                <TableCell>
                  <Link
                    to="/changes/$id"
                    params={{ id: c.request.id }}
                    search={(prev) => prev}
                    className="font-medium text-primary underline underline-offset-2"
                  >
                    <span className="font-mono">{displayText(c.request.id)}</span> {displayText(c.request.title)}
                  </Link>
                </TableCell>
                <TableCell>{c.verdict ? <VerdictBadge verdict={c.verdict} /> : "—"}</TableCell>
                <TableCell>
                  <ChangeStatusBadge status={c.request.status} />
                </TableCell>
                <TableCell>
                  {displayText(c.team)} / {displayText(c.request.project)}
                </TableCell>
                <TableCell>{displayText(c.author_label)}</TableCell>
                <TableCell className="text-xs text-muted-foreground">
                  <time dateTime={c.updated_at}>{displayText(c.updated_at)}</time>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  );
}
