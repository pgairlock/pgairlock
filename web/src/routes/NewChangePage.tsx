import { displayText } from "@/lib/display";
import { useId, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { LoaderCircle } from "lucide-react";
import { useApi } from "@/api/context";
import { basepath } from "@/api/mode";
import type { ChangeFileInput, ChangeStep } from "@/api/types";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/form";
import { GuardedButton } from "@/components/GuardedButton";
import { ErrorState } from "@/components/proof";
import { editChange, metadataEdit, rehearseAction } from "@/lib/permissions";
import { inferTransactional, migrationName } from "@/lib/sqlfile";

function FileField({ kind, sql, name, onSql, onName, disabled }: {
  kind: "V" | "U";
  sql: string;
  name: string;
  onSql: (v: string) => void;
  onName: (v: string) => void;
  disabled: boolean;
}) {
  const id = useId();
  const forward = kind === "V";
  const word = forward ? "forward" : "undo";
  return (
    <fieldset className="space-y-2 rounded-lg border border-border p-4" disabled={disabled}>
      <legend className="px-1 text-sm font-semibold">{forward ? "Forward migration (V)" : "Undo migration (U, optional)"}</legend>
      <div className="space-y-1">
        <Label htmlFor={`${id}-sql`}>{forward ? "Forward migration (SQL)" : "Undo migration (SQL, optional)"}</Label>
        <Textarea id={`${id}-sql`} className="min-h-32 font-mono text-xs" spellCheck={false} value={sql} onChange={(e) => onSql(e.target.value)} />
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="space-y-1">
          <Label htmlFor={`${id}-file`}>{`Load ${word} file`}</Label>
          <input
            id={`${id}-file`}
            type="file"
            accept=".sql,text/plain"
            className="block w-full text-sm file:mr-3 file:rounded-md file:border file:border-border file:bg-background file:px-3 file:py-1"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) void f.text().then((t) => (onSql(t), onName(f.name)));
            }}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${id}-name`}>{forward ? "Forward file name" : "Undo file name"}</Label>
          <Input id={`${id}-name`} className="font-mono" placeholder={migrationName(kind, "")} value={name} onChange={(e) => onName(e.target.value)} />
        </div>
      </div>
      {sql.trim() !== "" && (
        <p className="text-xs text-muted-foreground">
          {inferTransactional(sql) ? "Runs in a transaction" : "Runs outside a transaction (-- pgairlock:no-transaction)"}
        </p>
      )}
    </fieldset>
  );
}

export interface ChangeFormProps {
  projectId: string;
  /** Called with the change id once its rehearsal finished (the route then opens the proof page). */
  onRehearsed: (id: string) => void;
  /** Edit an existing draft instead of creating one. */
  edit?: { id: string; version: number; title: string; intent: string; files: ChangeFileInput[]; had_proof?: boolean };
}

/** New (or edited) change request → lint (findings shown) → rehearse (progress) → proof page. */
export function ChangeForm({ projectId, onRehearsed, edit }: ChangeFormProps) {
  const api = useApi();
  const qc = useQueryClient();
  const initial = (k: "V" | "U") => edit?.files.find((f) => f.kind === k);
  const [title, setTitle] = useState(edit?.title ?? "");
  const [intent, setIntent] = useState(edit?.intent ?? "");
  const [vSql, setVSql] = useState(initial("V")?.sql ?? "");
  const [vName, setVName] = useState(initial("V")?.name ?? "");
  const [uSql, setUSql] = useState(initial("U")?.sql ?? "");
  const [uName, setUName] = useState(initial("U")?.name ?? "");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"saving" | "rehearsing" | null>(null);
  const [step, setStep] = useState<ChangeStep | null>(null);
  const titleId = useId();

  const refresh = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: ["changes"] }),
      qc.invalidateQueries({ queryKey: ["project-changes", projectId] }),
      step && qc.invalidateQueries({ queryKey: ["change", step.id] }),
    ]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (vSql.trim() === "") return setError("The forward migration needs SQL.");
    const files: ChangeFileInput[] = [{ kind: "V", name: migrationName("V", vName), sql: vSql, transactional: inferTransactional(vSql) }];
    if (uSql.trim() !== "") files.push({ kind: "U", name: migrationName("U", uName), sql: uSql, transactional: inferTransactional(uSql) });
    setBusy("saving");
    try {
      let saved: ChangeStep;
      if (edit) {
        let version = edit.version;
        const meta: { title?: string; intent?: string } = {};
        if (title.trim() !== edit.title) meta.title = title.trim();
        if (intent.trim() !== edit.intent) meta.intent = intent.trim();
        if (Object.keys(meta).length > 0) version = (await api.updateChange(edit.id, version, meta)).version;
        saved = await api.editChange(edit.id, version, files);
      } else {
        saved = await api.createChange(projectId, { title: title.trim(), ...(intent.trim() ? { intent: intent.trim() } : {}), files });
      }
      setStep(saved);
      setStep(await api.lint(saved.id, saved.version));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
      void refresh();
    }
  }

  async function rehearse() {
    if (!step) return;
    setError(null);
    setBusy("rehearsing");
    try {
      const done = await api.rehearse(step.id, step.version);
      setStep(done);
      await refresh();
      onRehearsed(done.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  }

  const locked = step !== null || busy !== null;
  const meta = edit ? metadataEdit({ status: "draft", had_proof: edit.had_proof }) : { enabled: true };
  return (
    <div className="space-y-6">
      <form className="space-y-4" onSubmit={(e) => void submit(e)} noValidate>
        <div className="space-y-1">
          <Label htmlFor={titleId}>Title</Label>
          <Input id={titleId} value={title} disabled={locked || !meta.enabled} aria-describedby={meta.enabled ? undefined : `${titleId}-meta`} onChange={(e) => setTitle(e.target.value)} />
          {!meta.enabled && (
            <p id={`${titleId}-meta`} className="text-xs text-muted-foreground">
              {displayText(meta.reason)}
            </p>
          )}
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${titleId}-intent`}>Intent (optional)</Label>
          <Textarea
            id={`${titleId}-intent`}
            maxLength={2000}
            value={intent}
            disabled={locked || !meta.enabled}
            aria-describedby={`${titleId}-intent-help`}
            onChange={(e) => setIntent(e.target.value)}
          />
          <p id={`${titleId}-intent-help`} className="text-xs text-muted-foreground">
            Why this change, for the DBA who reviews it. Not part of the proof.
          </p>
        </div>
        <FileField kind="V" sql={vSql} name={vName} onSql={setVSql} onName={setVName} disabled={locked} />
        <FileField kind="U" sql={uSql} name={uName} onSql={setUSql} onName={setUName} disabled={locked} />
        {step === null && (
          <Button type="submit" disabled={busy !== null}>
            {busy === "saving" && <LoaderCircle aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
            {edit ? "Save and lint" : "Create and lint"}
          </Button>
        )}
      </form>

      {error && (
        <div role="alert" className="rounded-lg border border-red-border bg-red-bg p-3 text-sm text-red-fg">
          {displayText(error)}
        </div>
      )}

      {step && step.status === "draft" && busy === null && (
        <Button
          variant="outline"
          onClick={() => {
            setBusy("saving");
            setError(null);
            api
              .lint(step.id, step.version)
              .then(setStep, (err: unknown) => setError(err instanceof Error ? err.message : String(err)))
              .finally(() => setBusy(null));
          }}
        >
          Lint {displayText(step.id)} again
        </Button>
      )}

      {step && step.status !== "draft" && (
        <section aria-labelledby="lint-title" className="space-y-3">
          <h2 id="lint-title" className="text-lg font-semibold">
            Lint findings
          </h2>
          <p className="text-xs text-muted-foreground">
            <a className="font-mono text-primary underline underline-offset-2" href={`${basepath}/changes/${step.id}`}>
              {displayText(step.id)}
            </a>{" "}
            is {displayText(step.status.replace(/_/g, " "))}. Findings never decide the verdict; the rehearsal does.
          </p>
          {step.findings.length === 0 ? (
            <p className="text-sm">No lint findings.</p>
          ) : (
            <ul className="space-y-1 text-sm">
              {step.findings.map((f) => (
                <li key={`${f.rule}-${f.statement}-${f.message}`}>
                  <span className="font-mono font-semibold">{displayText(f.rule)}</span> · statement {f.statement}: {displayText(f.message)}
                </li>
              ))}
            </ul>
          )}
          <GuardedButton state={busy === "rehearsing" ? { enabled: false, reason: "The rehearsal is running." } : rehearseAction(step.status)} onClick={() => void rehearse()}>
            {busy === "rehearsing" && <LoaderCircle aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
            Rehearse on a clone
          </GuardedButton>
          {busy === "rehearsing" && (
            <p role="status" className="text-sm">
              Rehearsing {displayText(step.id)} on a clone: building the clone, running the workload and the attacks. This can take a few minutes.
            </p>
          )}
        </section>
      )}
    </div>
  );
}

function useOpenProof() {
  const navigate = useNavigate();
  return (id: string) => void navigate({ to: "/changes/$id", params: { id } });
}

export function NewChangePage({ projectId }: { projectId: string }) {
  const api = useApi();
  const project = useQuery({ queryKey: ["project", projectId], queryFn: () => api.getProject(projectId) });
  const openProof = useOpenProof();
  if (project.isError) return <ErrorState message={String(project.error)} onRetry={() => void project.refetch()} />;
  return (
    <div className="max-w-3xl space-y-4">
      <p className="text-xs text-muted-foreground">
        <a className="text-primary underline underline-offset-2" href={`${basepath}/projects/${projectId}`}>
          {displayText(project.data?.name ?? "Project")}
        </a>
      </p>
      <h1 className="text-xl font-semibold">New change request</h1>
      <ChangeForm projectId={projectId} onRehearsed={openProof} />
    </div>
  );
}

export function EditChangePage({ id }: { id: string }) {
  const api = useApi();
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.me() });
  const q = useQuery({ queryKey: ["change", id], queryFn: () => api.getChange(id) });
  const openProof = useOpenProof();
  if (q.isError) return <ErrorState message={String(q.error)} onRetry={() => void q.refetch()} />;
  if (!q.data || !me.data) return <p className="text-sm text-muted-foreground">Loading…</p>;
  const d = q.data;
  const allowed = editChange(me.data, d.team_id, { status: d.request.status, author_owner: d.author_owner });
  const files: ChangeFileInput[] = d.request.files.map((f) => ({
    kind: f.role === "undo" ? "U" : "V",
    name: f.name,
    sql: f.sql ?? "",
    transactional: f.transactional,
  }));
  return (
    <div className="max-w-3xl space-y-4">
      <h1 className="text-xl font-semibold">
        Edit <span className="font-mono">{displayText(d.request.id)}</span> {displayText(d.request.title)}
      </h1>
      {allowed.enabled ? (
        <ChangeForm projectId={d.project_id} onRehearsed={openProof} edit={{ id: d.request.id, version: d.version, title: d.request.title ?? "", intent: d.request.intent ?? "", files, had_proof: Boolean(d.request.proof_digest) }} />
      ) : (
        <p role="note" className="text-sm">
          {displayText(allowed.reason)}
        </p>
      )}
    </div>
  );
}
