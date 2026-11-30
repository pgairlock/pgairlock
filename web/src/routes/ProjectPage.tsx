import { displayText } from "@/lib/display";
import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "@/api/context";
import { ApiError } from "@/api/http";
import { basepath } from "@/api/mode";
import type { Budget, Connection, ConnectionKind, ConnectionPatch, Project, Viewer } from "@/api/types";
import { ConfirmDialog } from "@/components/ConfirmDialog";
import { Input, Label, Select } from "@/components/ui/form";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { GuardedButton } from "@/components/GuardedButton";
import { ChangeStatusBadge, EmptyState, ErrorState } from "@/components/proof";
import { budgetWrite, connectionWrite, deleteChange, editChange } from "@/lib/permissions";

const link = "text-primary underline underline-offset-2";
const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className="space-y-3">
      <h2 id={id} className="text-lg font-semibold">
        {displayText(title)}
      </h2>
      {children}
    </section>
  );
}

function Alert({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="rounded-md border border-red-border bg-red-bg p-2 text-sm text-red-fg">
      {children}
    </p>
  );
}

function ChangesSection({ project, viewer }: { project: Project; viewer: Viewer }) {
  const api = useApi();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["project-changes", project.id], queryFn: () => api.listProjectChanges(project.id) });
  const [deleting, setDeleting] = useState<{ id: string; version: number } | null>(null);
  return (
    <Section id="sec-changes" title="Change requests">
      <a className={`${link} text-sm`} href={`${basepath}/projects/${project.id}/changes/new`}>
        New change request
      </a>
      {q.isError && <ErrorState message={message(q.error)} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && <EmptyState title="No change requests">Create one with the form, the CLI or an agent token.</EmptyState>}
      {q.data && q.data.length > 0 && (
        <Table>
          <TableCaption>Change requests of this project</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>Change</TableHead>
              <TableHead>Status</TableHead>
              <TableHead>Author</TableHead>
              <TableHead>Edit</TableHead>
              <TableHead>Delete</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {q.data.map((c) => {
              const edit = editChange(viewer, project.team_id, { status: c.request.status, author_owner: c.author_owner });
              const del = deleteChange(viewer, project.team_id, { status: c.request.status, author_owner: c.author_owner, had_proof: Boolean(c.request.proof_digest) });
              return (
                <TableRow key={c.request.id}>
                  <TableCell>
                    <a className={`${link} font-medium`} href={`${basepath}/changes/${c.request.id}`}>
                      <span className="font-mono">{displayText(c.request.id)}</span> {displayText(c.request.title)}
                    </a>
                  </TableCell>
                  <TableCell>
                    <ChangeStatusBadge status={c.request.status} />
                  </TableCell>
                  <TableCell>{displayText(c.author_label)}</TableCell>
                  <TableCell>
                    {edit.enabled ? (
                      <a className={`${link} text-sm`} href={`${basepath}/changes/${c.request.id}/edit`} aria-label={displayText(`Edit ${c.request.id}`)}>
                        Edit
                      </a>
                    ) : (
                      <span className="text-xs text-muted-foreground">{displayText(edit.reason)}</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <GuardedButton
                      size="sm"
                      variant="destructive"
                      state={del}
                      aria-label={displayText(`Delete ${c.request.id}`)}
                      onClick={() => setDeleting({ id: c.request.id, version: c.version })}
                    >
                      Delete
                    </GuardedButton>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
      {deleting && (
        <ConfirmDialog
          title={displayText(`Delete ${deleting.id}?`)}
          confirmLabel="Delete draft"
          onCancel={() => setDeleting(null)}
          onConfirm={async () => {
            await api.deleteChange(deleting.id, deleting.version);
            setDeleting(null);
            await Promise.all([qc.invalidateQueries({ queryKey: ["project-changes", project.id] }), qc.invalidateQueries({ queryKey: ["changes"] })]);
          }}
        >
          This deletes the draft and its files. It cannot be undone; the audit log keeps a record.
        </ConfirmDialog>
      )}
    </Section>
  );
}

const kinds: { value: ConnectionKind; label: string }[] = [
  { value: "lab_target", label: "Lab target" },
  { value: "other", label: "Other" },
  { value: "lab_golden", label: "Lab golden" },
];

function ConnectionEditDialog({ conn, onCancel, onSave }: { conn: Connection; onCancel: () => void; onSave: (p: ConnectionPatch) => Promise<void> }) {
  const id = useId();
  const [env, setEnv] = useState(conn.env);
  const [dsn, setDsn] = useState("");
  const [sysId, setSysId] = useState(conn.system_identifier ?? "");
  return (
    <ConfirmDialog
      title={displayText(`Edit connection ${conn.env}`)}
      confirmLabel="Save connection"
      destructive={false}
      onCancel={onCancel}
      onConfirm={async () => {
        if (env.trim() === "") throw new Error("An environment name is required.");
        const patch: ConnectionPatch = {};
        if (env.trim() !== conn.env) patch.env = env.trim();
        if (dsn !== "") patch.dsn = dsn;
        if (sysId.trim() !== (conn.system_identifier ?? "")) patch.system_identifier = sysId.trim();
        await onSave(patch);
      }}
      body={
        <div className="space-y-3">
          <div className="space-y-1">
            <Label htmlFor={`${id}-env`}>Environment name</Label>
            <Input id={`${id}-env`} value={env} onChange={(e) => setEnv(e.target.value)} />
          </div>
          <div className="space-y-1">
            <Label htmlFor={`${id}-dsn`}>New DSN (leave empty to keep the current one)</Label>
            <Input id={`${id}-dsn`} type="password" autoComplete="off" className="font-mono" value={dsn} onChange={(e) => setDsn(e.target.value)} />
            {dsn !== "" && (
              <p className="rounded-md border border-amber-border bg-amber-bg p-2 text-xs text-amber-fg">
                A new DSN revokes the live approvals that use this environment.
              </p>
            )}
          </div>
          <div className="space-y-1">
            <Label htmlFor={`${id}-sys`}>System identifier (empty clears it)</Label>
            <Input id={`${id}-sys`} className="font-mono" value={sysId} onChange={(e) => setSysId(e.target.value)} />
          </div>
        </div>
      }
    >
      The current DSN is {displayText(conn.dsn_masked)}. Renaming the environment keeps its approvals; a new DSN revokes the live ones.
    </ConfirmDialog>
  );
}

function ConnectionsSection({ project, viewer }: { project: Project; viewer: Viewer }) {
  const api = useApi();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["connections", project.id], queryFn: () => api.listConnections(project.id) });
  const allowed = connectionWrite(viewer, project.team_id);
  const id = useId();
  const [env, setEnv] = useState("");
  const [kind, setKind] = useState<ConnectionKind>("lab_target");
  const [dsn, setDsn] = useState("");
  const [sysId, setSysId] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [dialog, setDialog] = useState<{ kind: "edit" | "delete"; conn: Connection } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const refresh = () =>
    Promise.all([qc.invalidateQueries({ queryKey: ["connections", project.id] }), qc.invalidateQueries({ queryKey: ["change"] })]);

  async function add(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (env.trim() === "" || dsn.trim() === "") return setError("An environment name and a DSN are required.");
    try {
      await api.createConnection(project.id, { env: env.trim(), kind, dsn, ...(sysId.trim() ? { system_identifier: sysId.trim() } : {}) });
      setEnv("");
      setDsn("");
      setSysId("");
      await qc.invalidateQueries({ queryKey: ["connections", project.id] });
      await qc.invalidateQueries({ queryKey: ["change"] });
    } catch (err) {
      setError(message(err));
    }
  }

  return (
    <Section id="sec-connections" title="Connections">
      {q.isError && <ErrorState message={message(q.error)} onRetry={() => void q.refetch()} />}
      {q.data && (
        <Table>
          <TableCaption>Connections (DSN masked)</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>Environment</TableHead>
              <TableHead>Kind</TableHead>
              <TableHead>DSN</TableHead>
              <TableHead>System identifier</TableHead>
              <TableHead>Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {q.data.map((c) => (
              <TableRow key={c.id}>
                <TableCell>{displayText(c.env)}</TableCell>
                <TableCell>{displayText(kinds.find((k) => k.value === c.kind)?.label ?? c.kind)}</TableCell>
                <TableCell className="font-mono text-xs">{displayText(c.dsn_masked)}</TableCell>
                <TableCell className="font-mono text-xs">{displayText(c.system_identifier ?? "—")}</TableCell>
                <TableCell>
                  <div className="flex flex-wrap gap-2">
                    <GuardedButton size="sm" variant="outline" state={allowed} aria-label={displayText(`Edit connection ${displayText(c.env)}`)} onClick={() => setDialog({ kind: "edit", conn: c })}>
                      Edit
                    </GuardedButton>
                    <GuardedButton size="sm" variant="destructive" state={allowed} aria-label={displayText(`Delete connection ${displayText(c.env)}`)} onClick={() => setDialog({ kind: "delete", conn: c })}>
                      Delete
                    </GuardedButton>
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {dialog?.kind === "delete" && (
        <ConfirmDialog
          title={displayText(`Delete connection ${dialog.conn.env}?`)}
          confirmLabel="Delete connection"
          onCancel={() => setDialog(null)}
          onConfirm={async () => {
            await api.deleteConnection(dialog.conn.id);
            setDialog(null);
            await refresh();
          }}
        >
          Rehearsals and approvals can no longer use this environment. An environment an approval points at cannot be deleted.
        </ConfirmDialog>
      )}
      {dialog?.kind === "edit" && (
        <ConnectionEditDialog
          conn={dialog.conn}
          onCancel={() => setDialog(null)}
          onSave={async (patch) => {
            const res = await api.updateConnection(dialog.conn.id, patch);
            setDialog(null);
            const n = res.revoked_approvals;
            setNotice(n > 0 ? `Connection saved. ${n} ${n === 1 ? "approval" : "approvals"} revoked.` : "Connection saved.");
            await Promise.all([refresh(), qc.invalidateQueries({ queryKey: ["project-changes", project.id] }), qc.invalidateQueries({ queryKey: ["changes"] })]);
          }}
        />
      )}
      <form className="grid gap-3 rounded-lg border border-border p-4 md:grid-cols-2" onSubmit={(e) => void add(e)} noValidate aria-label="Add connection">
        <div className="space-y-1">
          <Label htmlFor={`${id}-env`}>Environment name</Label>
          <Input id={`${id}-env`} value={env} disabled={!allowed.enabled} onChange={(e) => setEnv(e.target.value)} />
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${id}-kind`}>Kind</Label>
          <Select id={`${id}-kind`} value={kind} disabled={!allowed.enabled} onChange={(e) => setKind(e.target.value as ConnectionKind)}>
            {kinds.map((k) => (
              <option key={k.value} value={k.value}>
                {k.label}
              </option>
            ))}
          </Select>
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${id}-dsn`}>DSN</Label>
          <Input
            id={`${id}-dsn`}
            type="password"
            autoComplete="off"
            className="font-mono"
            value={dsn}
            disabled={!allowed.enabled}
            aria-describedby={`${id}-dsn-help`}
            onChange={(e) => setDsn(e.target.value)}
          />
          <p id={`${id}-dsn-help`} className="text-xs text-muted-foreground">
            Stored encrypted. It is only ever shown masked.
          </p>
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${id}-sys`}>System identifier (optional)</Label>
          <Input id={`${id}-sys`} className="font-mono" value={sysId} disabled={!allowed.enabled} onChange={(e) => setSysId(e.target.value)} />
        </div>
        <div className="md:col-span-2">
          <GuardedButton type="submit" state={allowed}>
            Add connection
          </GuardedButton>
        </div>
        {error && (
          <div className="md:col-span-2">
            <Alert>{displayText(error)}</Alert>
          </div>
        )}
      </form>
      {notice && (
        <p role="status" className="text-sm">
          {displayText(notice)}
        </p>
      )}
    </Section>
  );
}

const budgetKinds = ["write_stall_budget", "read_stall_budget"] as const;

function BudgetRow({ budget, editable, onSave, onDelete }: { budget: Budget; editable: boolean; onSave: (ms: number) => Promise<void>; onDelete: () => void }) {
  const id = useId();
  const [value, setValue] = useState(String(budget.budget_ms));
  return (
    <TableRow>
      <TableCell className="font-mono text-xs">{displayText(budget.invariant)}</TableCell>
      <TableCell>
        {editable ? (
          <form
            className="flex items-center gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              void onSave(Number(value));
            }}
          >
            <label htmlFor={id} className="sr-only">
              {displayText(`Budget for ${budget.invariant} (ms)`)}
            </label>
            <Input id={id} type="number" min={0} step={1} className="w-28 font-mono" value={value} onChange={(e) => setValue(e.target.value)} />
            <GuardedButton type="submit" size="sm" variant="outline" state={{ enabled: true }} aria-label={displayText(`Save budget for ${budget.invariant}`)}>
              Save
            </GuardedButton>
            <GuardedButton type="button" size="sm" variant="destructive" state={{ enabled: true }} aria-label={displayText(`Delete budget for ${budget.invariant}`)} onClick={onDelete}>
              Delete
            </GuardedButton>
          </form>
        ) : (
          <span className="font-mono">{budget.budget_ms} ms</span>
        )}
      </TableCell>
    </TableRow>
  );
}

function BudgetsSection({ project, viewer }: { project: Project; viewer: Viewer }) {
  const api = useApi();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["budgets", project.id], queryFn: () => api.listBudgets(project.id) });
  const allowed = budgetWrite(viewer, project.team_id);
  const id = useId();
  const [kind, setKind] = useState<(typeof budgetKinds)[number]>("write_stall_budget");
  const [table, setTable] = useState("");
  const [ms, setMs] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [deleting, setDeleting] = useState<string | null>(null);
  const staleRefresh = () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: ["project-changes", project.id] }),
      qc.invalidateQueries({ queryKey: ["changes"] }),
      qc.invalidateQueries({ queryKey: ["change"] }),
    ]);

  async function save(invariant: string, value: number) {
    setError(null);
    setSaved(false);
    if (!Number.isInteger(value) || value < 0) return setError("A budget is a whole number of milliseconds, 0 or more.");
    try {
      const all = await api.setBudget(project.id, invariant, value);
      qc.setQueryData(["budgets", project.id], all);
      setSaved(true);
      // A budget is a manifest input: the server made the project's proofs stale.
      await Promise.all([
        qc.invalidateQueries({ queryKey: ["project-changes", project.id] }),
        qc.invalidateQueries({ queryKey: ["changes"] }),
        qc.invalidateQueries({ queryKey: ["change"] }),
      ]);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : message(err));
    }
  }

  return (
    <Section id="sec-budgets" title="Lock budgets">
      <p className="text-xs text-muted-foreground">Changing a budget makes existing proofs of this project stale; they must be rehearsed again.</p>
      {q.isError && <ErrorState message={message(q.error)} onRetry={() => void q.refetch()} />}
      {q.data && (
        <Table>
          <TableCaption>Lock budgets</TableCaption>
          <TableHeader>
            <TableRow>
              <TableHead>Invariant</TableHead>
              <TableHead>Budget</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {q.data.map((b) => (
              <BudgetRow key={`${b.invariant}-${b.budget_ms}`} budget={b} editable={allowed.enabled} onSave={(v) => save(b.invariant, v)} onDelete={() => setDeleting(b.invariant)} />
            ))}
          </TableBody>
        </Table>
      )}
      <form
        className="grid gap-3 rounded-lg border border-border p-4 md:grid-cols-3"
        aria-label="Set a lock budget"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (!/^[A-Za-z_][\w$]*\.[A-Za-z_][\w$]*$/.test(table.trim())) return setError("Name the table as schema.table, for example public.orders.");
          if (ms.trim() === "") return setError("A budget is a whole number of milliseconds, 0 or more.");
          void save(`${kind}.${table.trim()}`, Number(ms)).then(() => (setTable(""), setMs("")));
        }}
      >
        <div className="space-y-1">
          <Label htmlFor={`${id}-kind`}>Invariant</Label>
          <Select id={`${id}-kind`} value={kind} disabled={!allowed.enabled} onChange={(e) => setKind(e.target.value as (typeof budgetKinds)[number])}>
            {budgetKinds.map((k) => (
              <option key={k} value={k}>
                {displayText(k)}
              </option>
            ))}
          </Select>
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${id}-table`}>Table</Label>
          <Input id={`${id}-table`} className="font-mono" placeholder="public.orders" value={table} disabled={!allowed.enabled} onChange={(e) => setTable(e.target.value)} />
        </div>
        <div className="space-y-1">
          <Label htmlFor={`${id}-ms`}>Budget (ms)</Label>
          <Input id={`${id}-ms`} type="number" min={0} step={1} className="font-mono" value={ms} disabled={!allowed.enabled} onChange={(e) => setMs(e.target.value)} />
        </div>
        <div className="md:col-span-3">
          <GuardedButton type="submit" state={allowed}>
            Set budget
          </GuardedButton>
        </div>
      </form>
      {error && <Alert>{displayText(error)}</Alert>}
      {deleting && (
        <ConfirmDialog
          title={displayText(`Delete budget ${deleting}?`)}
          confirmLabel="Delete budget"
          onCancel={() => setDeleting(null)}
          onConfirm={async () => {
            const all = await api.deleteBudget(project.id, deleting);
            qc.setQueryData(["budgets", project.id], all);
            setDeleting(null);
            await staleRefresh();
          }}
        >
          Proofs of this project become stale and must be rehearsed again.
        </ConfirmDialog>
      )}
      {saved && (
        <p role="status" className="text-sm">
          Budget saved. Proofs of this project are now stale.
        </p>
      )}
    </Section>
  );
}

export function ProjectPage({ projectId }: { projectId: string }) {
  const api = useApi();
  const me = useQuery({ queryKey: ["me"], queryFn: () => api.me() });
  const p = useQuery({ queryKey: ["project", projectId], queryFn: () => api.getProject(projectId) });
  if (p.error instanceof ApiError && p.error.code === "not_found") {
    return (
      <section aria-labelledby="project-not-found" className="space-y-2">
        <h1 id="project-not-found" className="text-xl font-semibold">
          Project not found
        </h1>
        <p className="text-sm">This project does not exist or is not visible to you.</p>
        <a href={`${basepath}/projects`} className={`${link} text-sm`}>
          Back to projects
        </a>
      </section>
    );
  }
  if (p.isError) return <ErrorState message={message(p.error)} onRetry={() => void p.refetch()} />;
  if (me.isError) return <ErrorState message={message(me.error)} onRetry={() => void me.refetch()} />;
  if (!p.data || !me.data) return <p className="text-sm text-muted-foreground">Loading…</p>;
  return (
    <div className="space-y-8">
      <h1 className="text-xl font-semibold">{displayText(p.data.name)}</h1>
      <ChangesSection project={p.data} viewer={me.data} />
      <ConnectionsSection project={p.data} viewer={me.data} />
      <BudgetsSection project={p.data} viewer={me.data} />
    </div>
  );
}

export function ProjectsPage() {
  const api = useApi();
  const q = useQuery({ queryKey: ["projects"], queryFn: () => api.listProjects() });
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">Projects</h1>
      {q.isError && <ErrorState message={message(q.error)} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && <EmptyState title="No projects">Projects of your teams appear here.</EmptyState>}
      <ul className="space-y-2">
        {q.data?.map((p) => (
          <li key={p.id} className="flex flex-wrap items-center gap-4 text-sm">
            <a className={`${link} font-medium`} href={`${basepath}/projects/${p.id}`}>
              {displayText(p.name)}
            </a>
            <a className={link} href={`${basepath}/projects/${p.id}/changes/new`} aria-label={displayText(`New change request in ${p.name}`)}>
              New change request
            </a>
          </li>
        ))}
      </ul>
    </div>
  );
}
