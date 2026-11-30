import { displayText } from "@/lib/display";
import { useEffect, useId, useRef, useState } from "react";
import type { DecisionAction, DecisionRequest, DecisionResult, Environment, Viewer } from "@/api/types";
import type { ChangeStatus, Proof } from "@/schema";
import { Button } from "@/components/ui/button";
import { Input, Label, Select, Textarea } from "@/components/ui/form";
import { decisionAvailability, EXCEPTION_REASON_MIN } from "@/lib/decision";
import { verdictStatus } from "@/lib/status";

const actionLabel: Record<DecisionAction, string> = {
  approve: "Approve",
  approve_with_exception: "Approve with exception",
  reject: "Reject",
};

export interface DecisionPanelProps {
  viewer: Viewer;
  change: { id: string; status: ChangeStatus; author_owner: string; version: number };
  proof: Proof | null;
  environments: Environment[];
  onDecide: (req: DecisionRequest) => Promise<DecisionResult>;
}

/** What the confirmation was opened on. A decision may only be submitted while this still matches the props. */
interface Snapshot {
  action: DecisionAction;
  key: string;
  change_id: string;
  version: number;
  proof_digest: string;
  manifest_sha: string;
  verdict: Proof["verdict"];
}

const STALE_NOTICE =
  "The change, its proof or the available actions changed while the confirmation was open. Review the updated content and start again.";

export function DecisionPanel({ viewer, change, proof, environments, onDecide }: DecisionPanelProps) {
  const avail = decisionAvailability(viewer, change, proof?.verdict ?? null);
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const pending = snap?.action ?? null;
  const [env, setEnv] = useState(environments[0]?.id ?? "");
  const [reason, setReason] = useState("");
  const [typed, setTyped] = useState("");
  const [result, setResult] = useState<DecisionResult | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const confirmRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const baseId = useId();

  // Everything the confirmation displays or relies on. Any change invalidates an open confirmation.
  const contentKey = (a: DecisionAction) =>
    JSON.stringify([
      a,
      change.id,
      change.version,
      change.status,
      change.author_owner,
      proof?.proof_digest ?? null,
      proof?.manifest_sha ?? null,
      proof?.verdict ?? null,
      avail[a].enabled,
      environments.map((e) => [e.id, e.name]),
    ]);
  const current = pending ? contentKey(pending) === snap?.key : false;

  useEffect(() => {
    if (pending) confirmRef.current?.focus();
  }, [pending]);

  const close = () => {
    setSnap(null);
    setTyped("");
    setReason("");
    triggerRef.current?.focus();
  };

  // While a submit is in flight the parent may refetch; the in-flight request already carries the snapshot.
  useEffect(() => {
    if (snap && !busy && !current) {
      close();
      setNotice(STALE_NOTICE);
    }
  });

  if (!environments.some((e) => e.id === env) && environments[0] && env !== environments[0].id) {
    setEnv(environments[0].id);
  }

  const open = (a: DecisionAction, trigger: HTMLButtonElement) => {
    if (!proof) return;
    triggerRef.current = trigger;
    setResult(null);
    setNotice(null);
    setTyped("");
    setReason("");
    setSnap({
      action: a,
      key: contentKey(a),
      change_id: change.id,
      version: change.version,
      proof_digest: proof.proof_digest,
      manifest_sha: proof.manifest_sha,
      verdict: proof.verdict,
    });
  };

  const needsReason = pending === "approve_with_exception" || pending === "reject";
  const reasonOk =
    pending === "approve_with_exception"
      ? reason.trim().length >= EXCEPTION_REASON_MIN
      : pending === "reject"
        ? reason.trim().length > 0
        : true;
  const needsEnv = pending === "approve" || pending === "approve_with_exception";
  const envOk = environments.some((e) => e.id === env);
  const canConfirm =
    !!snap && current && avail[snap.action].enabled && typed === snap.change_id && reasonOk && (!needsEnv || envOk) && !busy;

  async function confirm() {
    if (!snap || !canConfirm) return;
    setBusy(true);
    try {
      const res = await onDecide({
        action: snap.action,
        change_id: snap.change_id,
        proof_digest: snap.proof_digest,
        manifest_sha: snap.manifest_sha,
        environment_id: needsEnv ? env : undefined,
        reason: needsReason ? reason.trim() : undefined,
        expected_version: snap.version,
      });
      setResult(res);
      if (res.ok) close();
    } catch (err) {
      setResult({
        ok: false,
        error: { code: "request_failed", message: err instanceof Error ? err.message : "The decision could not be sent." },
      });
    } finally {
      setBusy(false);
    }
  }

  const envName = environments.find((e) => e.id === env)?.name ?? "—";

  return (
    <section aria-labelledby={`${baseId}-title`} className="rounded-lg border border-border p-4">
      <h2 id={`${baseId}-title`} className="mb-3 text-lg font-semibold">
        Decision
      </h2>
      <div className="flex flex-col gap-3">
        {(Object.keys(actionLabel) as DecisionAction[]).map((a) => {
          const s = avail[a];
          const reasonId = `${baseId}-${a}-reason`;
          return (
            <div key={a}>
              <Button
                variant={a === "approve" ? "default" : a === "reject" ? "destructive" : "warning"}
                aria-disabled={!s.enabled}
                aria-describedby={s.enabled ? undefined : reasonId}
                className="w-full"
                onClick={(e) => {
                  if (s.enabled) open(a, e.currentTarget);
                }}
              >
                {actionLabel[a]}
              </Button>
              {!s.enabled && (
                <p id={reasonId} className="mt-1 text-xs text-muted-foreground">
                  {displayText(s.reason)}
                </p>
              )}
            </div>
          );
        })}
      </div>

      {snap && current && (
        <div
          ref={confirmRef}
          tabIndex={-1}
          role="group"
          aria-label={displayText(`Confirm: ${actionLabel[snap.action]}`)}
          onKeyDown={(e) => {
            if (e.key === "Escape") close();
          }}
          className="mt-4 space-y-3 rounded-md border border-border bg-muted p-3"
        >
          <p className="text-sm font-semibold">You are about to: {actionLabel[snap.action]}</p>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
            <dt>Change</dt>
            <dd className="font-mono">{displayText(snap.change_id)}</dd>
            <dt>Version</dt>
            <dd>{snap.version}</dd>
            <dt>Verdict</dt>
            <dd>{verdictStatus[snap.verdict].long}</dd>
            <dt>Proof digest</dt>
            <dd className="font-mono break-all">{displayText(snap.proof_digest)}</dd>
            <dt>Manifest</dt>
            <dd className="font-mono break-all">{displayText(snap.manifest_sha)}</dd>
            <dt>Environment</dt>
            <dd>{displayText(envName)}</dd>
          </dl>
          {needsEnv && (
            <div className="space-y-1">
              <Label htmlFor={`${baseId}-env`}>Target environment</Label>
              <Select id={`${baseId}-env`} value={env} onChange={(e) => setEnv(e.target.value)}>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {displayText(e.name)}
                  </option>
                ))}
              </Select>
            </div>
          )}
          {needsReason && (
            <div className="space-y-1">
              <Label htmlFor={`${baseId}-why`}>
                Reason{snap.action === "approve_with_exception" ? ` (at least ${EXCEPTION_REASON_MIN} characters)` : ""}
              </Label>
              <Textarea id={`${baseId}-why`} value={reason} onChange={(e) => setReason(e.target.value)} />
            </div>
          )}
          <div className="space-y-1">
            <Label htmlFor={`${baseId}-typed`}>Type {displayText(snap.change_id)} to confirm</Label>
            <Input
              id={`${baseId}-typed`}
              value={typed}
              autoComplete="off"
              onChange={(e) => setTyped(e.target.value)}
            />
          </div>
          <div className="flex gap-2">
            <Button disabled={!canConfirm} onClick={confirm}>
              Confirm {actionLabel[snap.action].toLowerCase()}
            </Button>
            <Button variant="outline" onClick={close}>
              Cancel
            </Button>
          </div>
        </div>
      )}

      <div role="status" className="mt-3 text-sm">
        {notice && <p className="text-amber-fg">{displayText(notice)}</p>}
        {result?.ok && <p>Decision recorded: {displayText(result.status?.replace(/_/g, " "))}.</p>}
        {result && !result.ok && (
          <p className="text-red-fg">
            {displayText(result.error?.code)}: {displayText(result.error?.message)}
          </p>
        )}
      </div>
    </section>
  );
}
