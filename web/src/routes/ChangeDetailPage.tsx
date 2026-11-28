import type { ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "@/api/context";
import { ApiError } from "@/api/http";
import { basepath } from "@/api/mode";
import type { ChangeDetail, Viewer } from "@/api/types";
import type { Proof } from "@/schema";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import {
  AiNotesList,
  AttackCard,
  ChangeStatusBadge,
  DecisionPanel,
  EmptyState,
  ErrorState,
  EvidenceLinks,
  InvariantTable,
  ManifestFingerprint,
  NotCheckedList,
  ObservationTable,
  StatusTimeline,
  VerdictBadge,
  WarningsList,
} from "@/components/proof";
import { verdictReasons } from "@/lib/summary";
import { toneClasses, verdictStatus } from "@/lib/status";
import { cn } from "@/lib/utils";

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = `sec-${title.toLowerCase().replace(/[^a-z]+/g, "-")}`;
  return (
    <section aria-labelledby={id} className="space-y-2">
      <h2 id={id} className="text-lg font-semibold">
        {title}
      </h2>
      {children}
    </section>
  );
}

function PlanTable({ proof }: { proof: Proof }) {
  return (
    <Table>
      <TableCaption>Plan: statements with operation and lock</TableCaption>
      <TableHeader>
        <TableRow>
          <TableHead>#</TableHead>
          <TableHead>Operation</TableHead>
          <TableHead>Lock</TableHead>
          <TableHead>Subjects</TableHead>
          <TableHead>Requires</TableHead>
          <TableHead>SQL</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {proof.change.statements.map((s) => (
          <TableRow key={s.n}>
            <TableCell>{s.n}</TableCell>
            <TableCell className="font-mono text-xs">{s.operation}</TableCell>
            <TableCell className="font-mono text-xs font-semibold">{s.lock}</TableCell>
            <TableCell className="font-mono text-xs">{s.subjects.join(", ")}</TableCell>
            <TableCell className="font-mono text-xs">{s.requires.join(", ")}</TableCell>
            <TableCell>
              <pre className="max-w-xl overflow-x-auto font-mono text-xs whitespace-pre-wrap">{s.sql}</pre>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

export function ProofView({ detail, viewer }: { detail: ChangeDetail; viewer: Viewer }) {
  const api = useApi();
  const qc = useQueryClient();
  const proof = detail.proof;
  const r = detail.request;
  return (
    <div className="space-y-6">
      <div className="space-y-2">
        <p className="text-xs text-muted-foreground">
          {detail.team} / {r.project} · author: {detail.author_label}
        </p>
        <h1 className="text-xl font-semibold">
          <span className="font-mono">{r.id}</span> {r.title}
        </h1>
        <div className="flex flex-wrap items-center gap-3">
          <ChangeStatusBadge status={r.status} />
          <StatusTimeline status={r.status} />
        </div>
      </div>

      <div className="grid gap-6 lg:grid-cols-[1fr_22rem]">
        <div className="space-y-4">
          {proof ? (
            <div className={cn("space-y-3 rounded-lg border p-4", toneClasses[verdictStatus[proof.verdict].tone])}>
              <VerdictBadge verdict={proof.verdict} size="lg" />
              <ul className="space-y-1 text-sm">
                {verdictReasons(proof).map((l) => (
                  <li key={l.text}>
                    {l.text} {l.evidence.length > 0 && <EvidenceLinks ids={l.evidence} />}
                  </li>
                ))}
              </ul>
              <p className="text-xs font-medium">Label: {proof.label}</p>
            </div>
          ) : (
            <EmptyState title="No proof yet">Rehearse this change to produce a proof.</EmptyState>
          )}
          {proof && <ManifestFingerprint proofDigest={proof.proof_digest} manifestSha={proof.manifest_sha} />}
        </div>
        <DecisionPanel
          viewer={viewer}
          change={{ id: r.id, status: r.status, author_owner: detail.author_owner, version: detail.version }}
          proof={proof}
          environments={detail.environments}
          onDecide={async (req) => {
            const res = await api.decide(req);
            await qc.invalidateQueries({ queryKey: ["change", r.id] });
            await qc.invalidateQueries({ queryKey: ["changes"] });
            return res;
          }}
        />
      </div>

      {proof && (
        <>
          <Section title="Plan">
            <PlanTable proof={proof} />
          </Section>
          <Section title="Invariants">
            <InvariantTable invariants={proof.invariants} />
          </Section>
          <Section title="Attacks">
            {proof.attacks.length === 0 ? (
              <p className="text-sm">No attacks ran.</p>
            ) : (
              <div className="grid gap-3 md:grid-cols-2">
                {proof.attacks.map((a) => (
                  <AttackCard key={a.id} attack={a} />
                ))}
              </div>
            )}
          </Section>
          <div className="grid gap-6 md:grid-cols-2">
            <Section title="Warnings">
              <WarningsList items={proof.warnings} />
            </Section>
            <Section title="Not checked">
              <NotCheckedList items={proof.not_checked} />
            </Section>
          </div>
          <Section title="Observations">
            <p className="text-xs text-muted-foreground">
              Trials:{" "}
              {proof.trials
                .map((t) =>
                  t.kind === "performance"
                    ? `performance (offered ${t.offered_qps} qps, completed ${t.completed_qps} qps)`
                    : `correctness (fixture seed ${t.fixture_seed})`,
                )
                .join("; ")}
            </p>
            <ObservationTable observations={proof.observations} />
          </Section>
          <Section title="Model notes">
            <p className="text-xs text-muted-foreground">Written by a model, citing observations. Never decides the verdict.</p>
            <AiNotesList items={proof.ai_notes} />
          </Section>
        </>
      )}
    </div>
  );
}

export function ChangeDetailPage({ id }: { id: string }) {
  const api = useApi();
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.me() });
  const q = useQuery({ queryKey: ["change", id], queryFn: () => api.getChange(id) });
  // Missing and another team's change look the same (the server answers 404 for both).
  if (q.error instanceof ApiError && q.error.code === "not_found") {
    return (
      <section aria-labelledby="not-found-title" className="space-y-2">
        <h1 id="not-found-title" className="text-xl font-semibold">
          Change request not found
        </h1>
        <p className="text-sm">{q.error.message}</p>
        <a href={`${basepath}/changes`} className="text-sm text-primary underline underline-offset-2">
          Back to the change queue
        </a>
      </section>
    );
  }
  if (q.isError) return <ErrorState message={String(q.error)} onRetry={() => void q.refetch()} />;
  if (me.isError) return <ErrorState message={String(me.error)} onRetry={() => void me.refetch()} />;
  if (!q.data || !me.data) return <p className="text-sm text-muted-foreground">Loading…</p>;
  return <ProofView detail={q.data} viewer={me.data} />;
}
