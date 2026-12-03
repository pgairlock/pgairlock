import { displayText } from "@/lib/display";
import { useState, type ReactNode } from "react";
import { LoaderCircle } from "lucide-react";
import { GuardedButton } from "@/components/GuardedButton";
import { deleteChange, editChange, lintAction, rehearseAction, roleIn } from "@/lib/permissions";
import { ConfirmDialog } from "@/components/ConfirmDialog";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "@/api/context";
import { ApiError } from "@/api/http";
import { basepath } from "@/api/mode";
import type { ChangeDetail, LintFinding, Viewer } from "@/api/types";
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
import { lockWaitNote, verdictReasons } from "@/lib/summary";
import { toneClasses, verdictStatus } from "@/lib/status";
import { cn } from "@/lib/utils";

function Section({ title, children }: { title: string; children: ReactNode }) {
  const id = `sec-${title.toLowerCase().replace(/[^a-z]+/g, "-")}`;
  return (
    <section aria-labelledby={id} className="space-y-2">
      <h2 id={id} className="text-lg font-semibold">
        {displayText(title)}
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
            <TableCell className="font-mono text-xs">{displayText(s.operation)}</TableCell>
            <TableCell className="font-mono text-xs font-semibold">{displayText(s.lock)}</TableCell>
            <TableCell className="font-mono text-xs">{displayText(s.subjects.join(", "))}</TableCell>
            <TableCell className="font-mono text-xs">{displayText(s.requires.join(", "))}</TableCell>
            <TableCell>
              <pre className="max-w-xl overflow-x-auto font-mono text-xs whitespace-pre-wrap">{displayText(s.sql)}</pre>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

/** Edit, lint and rehearse, with the state machine's reasons when unavailable. */
function ChangeSteps({ detail, viewer, onDeleted }: { detail: ChangeDetail; viewer: Viewer; onDeleted: (projectId: string) => void }) {
  const api = useApi();
  const qc = useQueryClient();
  const r = detail.request;
  const del = deleteChange(viewer, detail.team_id, { status: r.status, author_owner: detail.author_owner, had_proof: Boolean(r.proof_digest) });
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [busy, setBusy] = useState<"lint" | "rehearse" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [findings, setFindings] = useState<LintFinding[] | null>(null);
  const edit = editChange(viewer, detail.team_id, { status: r.status, author_owner: detail.author_owner });
  const run = async (what: "lint" | "rehearse") => {
    setBusy(what);
    setError(null);
    try {
      const step = what === "lint" ? await api.lint(r.id, detail.version) : await api.rehearse(r.id, detail.version);
      if (what === "lint") setFindings(step.findings);
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["change", r.id] }),
        qc.invalidateQueries({ queryKey: ["changes"] }),
        qc.invalidateQueries({ queryKey: ["project-changes", detail.project_id] }),
      ]);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };
  const running = { enabled: false, reason: "A step is running." };
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-start gap-3">
        <GuardedButton variant="outline" size="sm" state={busy ? running : lintAction(r.status)} onClick={() => void run("lint")}>
          Lint
        </GuardedButton>
        <GuardedButton variant="outline" size="sm" state={busy ? running : rehearseAction(r.status)} onClick={() => void run("rehearse")}>
          {busy === "rehearse" && <LoaderCircle aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
          Rehearse on a clone
        </GuardedButton>
        {edit.enabled && (
          <a className="inline-flex h-8 items-center text-sm text-primary underline underline-offset-2" href={`${basepath}/changes/${r.id}/edit`} aria-label={displayText(`Edit ${r.id}`)}>
            Edit files
          </a>
        )}
        {del.enabled && (
          <GuardedButton variant="destructive" size="sm" state={del} aria-label={displayText(`Delete ${r.id}`)} onClick={() => setConfirmDelete(true)}>
            Delete draft
          </GuardedButton>
        )}
        <a className="inline-flex h-8 items-center text-sm text-primary underline underline-offset-2" href={`${basepath}/projects/${detail.project_id}`}>
          Project
        </a>
      </div>
      {confirmDelete && (
        <ConfirmDialog
          title={displayText(`Delete ${r.id}?`)}
          confirmLabel="Delete draft"
          onCancel={() => setConfirmDelete(false)}
          onConfirm={async () => {
            await api.deleteChange(r.id, detail.version);
            setConfirmDelete(false);
            await Promise.all([qc.invalidateQueries({ queryKey: ["changes"] }), qc.invalidateQueries({ queryKey: ["project-changes", detail.project_id] })]);
            onDeleted(detail.project_id);
          }}
        >
          This deletes the draft and its files. It cannot be undone; the audit log keeps a record.
        </ConfirmDialog>
      )}
      {busy === "rehearse" && (
        <p role="status" className="text-sm">
          Rehearsing {displayText(r.id)} on a clone: building the clone, running the workload and the attacks.
        </p>
      )}
      {findings && (
        <p className="text-sm">
          {displayText(findings.length === 0 ? "Lint: no findings." : `Lint: ${findings.map((f) => `${f.rule} (statement ${f.statement}): ${f.message}`).join("; ")}`)}
        </p>
      )}
      {error && (
        <p role="alert" className="rounded-md border border-red-border bg-red-bg p-2 text-sm text-red-fg">
          {displayText(error)}
        </p>
      )}
    </div>
  );
}

const openProject = (projectId: string) => window.location.assign(`${basepath}/projects/${projectId}`);

export function ProofView({ detail, viewer: signedIn, onDeleted = openProject }: { detail: ChangeDetail; viewer: Viewer; onDeleted?: (projectId: string) => void }) {
  const api = useApi();
  const qc = useQueryClient();
  const proof = detail.proof;
  const r = detail.request;
  // Decisions use the viewer's role in this change's team, not their highest role anywhere.
  const viewer: Viewer = { ...signedIn, role: roleIn(signedIn, detail.team_id) };
  return (
    <div className="space-y-6">
      <div className="space-y-2">
        <p className="text-xs text-muted-foreground">
          {displayText(detail.team)} / {displayText(r.project)} · author: {displayText(detail.author_label)}
        </p>
        <h1 className="text-xl font-semibold">
          <span className="font-mono">{displayText(r.id)}</span> {displayText(r.title)}
        </h1>
        <div className="flex flex-wrap items-center gap-3">
          <ChangeStatusBadge status={r.status} />
          <StatusTimeline status={r.status} />
        </div>
        {r.intent && <p className="text-sm">Intent: {displayText(r.intent)}</p>}
        <ChangeSteps detail={detail} viewer={viewer} onDeleted={onDeleted} />
        {r.status === "stale" && (
          <p role="note" className="rounded-md border border-amber-border bg-amber-bg p-3 text-sm text-amber-fg">
            This proof is stale: the change or its inputs changed after it was made. Lint and rehearse again before deciding.
          </p>
        )}
      </div>

      <div className="grid gap-6 lg:grid-cols-[1fr_22rem]">
        <div className="space-y-4">
          {proof ? (
            <div className={cn("space-y-3 rounded-lg border p-4", toneClasses[verdictStatus[proof.verdict].tone])}>
              <VerdictBadge verdict={proof.verdict} size="lg" />
              <ul className="space-y-1 text-sm">
                {verdictReasons(proof).map((l) => (
                  <li key={l.text}>
                    {displayText(l.text)} {l.evidence.length > 0 && <EvidenceLinks ids={l.evidence} />}
                  </li>
                ))}
              </ul>
              <p className="text-xs font-medium">Label: {displayText(proof.label)}</p>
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
            {proof.evaluation === "lock_wait/v1" && <p className="text-xs text-muted-foreground">{lockWaitNote}</p>}
            <InvariantTable invariants={proof.invariants} observations={proof.observations} evaluation={proof.evaluation} />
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
        <p className="text-sm">{displayText(q.error.message)}</p>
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
