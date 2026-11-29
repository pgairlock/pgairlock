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

export function DecisionPanel({ viewer, change, proof, environments, onDecide }: DecisionPanelProps) {
  const avail = decisionAvailability(viewer, change, proof?.verdict ?? null);
  const [pending, setPending] = useState<DecisionAction | null>(null);
  const [env, setEnv] = useState(environments[0]?.id ?? "");
  const [reason, setReason] = useState("");
  const [typed, setTyped] = useState("");
  const [result, setResult] = useState<DecisionResult | null>(null);
  const [busy, setBusy] = useState(false);
  const confirmRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const baseId = useId();

  useEffect(() => {
    if (pending) confirmRef.current?.focus();
  }, [pending]);

  const close = () => {
    setPending(null);
    setTyped("");
    setReason("");
    triggerRef.current?.focus();
  };

  const needsReason = pending === "approve_with_exception" || pending === "reject";
  const reasonOk =
    pending === "approve_with_exception"
      ? reason.trim().length >= EXCEPTION_REASON_MIN
      : pending === "reject"
        ? reason.trim().length > 0
        : true;
  const needsEnv = pending === "approve" || pending === "approve_with_exception";
  const canConfirm = !!pending && !!proof && typed === change.id && reasonOk && (!needsEnv || !!env) && !busy;

  async function confirm() {
    if (!pending || !proof || !canConfirm) return;
    setBusy(true);
    const res = await onDecide({
      action: pending,
      change_id: change.id,
      proof_digest: proof.proof_digest,
      manifest_sha: proof.manifest_sha,
      environment_id: needsEnv ? env : undefined,
      reason: needsReason ? reason.trim() : undefined,
      expected_version: change.version,
    });
    setBusy(false);
    setResult(res);
    if (res.ok) close();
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
                  if (!s.enabled) return;
                  triggerRef.current = e.currentTarget;
                  setResult(null);
                  setPending(a);
                }}
              >
                {actionLabel[a]}
              </Button>
              {!s.enabled && (
                <p id={reasonId} className="mt-1 text-xs text-muted-foreground">
                  {s.reason}
                </p>
              )}
            </div>
          );
        })}
      </div>

      {pending && proof && (
        <div
          ref={confirmRef}
          tabIndex={-1}
          role="group"
          aria-label={`Confirm: ${actionLabel[pending]}`}
          onKeyDown={(e) => {
            if (e.key === "Escape") close();
          }}
          className="mt-4 space-y-3 rounded-md border border-border bg-muted p-3"
        >
          <p className="text-sm font-semibold">You are about to: {actionLabel[pending]}</p>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
            <dt>Change</dt>
            <dd className="font-mono">{change.id}</dd>
            <dt>Verdict</dt>
            <dd>{verdictStatus[proof.verdict].long}</dd>
            <dt>Proof digest</dt>
            <dd className="font-mono break-all">{proof.proof_digest}</dd>
            <dt>Manifest</dt>
            <dd className="font-mono break-all">{proof.manifest_sha}</dd>
            {needsEnv && (
              <>
                <dt>Environment</dt>
                <dd>{envName}</dd>
              </>
            )}
          </dl>
          {needsEnv && (
            <div className="space-y-1">
              <Label htmlFor={`${baseId}-env`}>Target environment</Label>
              <Select id={`${baseId}-env`} value={env} onChange={(e) => setEnv(e.target.value)}>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </Select>
            </div>
          )}
          {needsReason && (
            <div className="space-y-1">
              <Label htmlFor={`${baseId}-why`}>
                Reason{pending === "approve_with_exception" ? ` (at least ${EXCEPTION_REASON_MIN} characters)` : ""}
              </Label>
              <Textarea id={`${baseId}-why`} value={reason} onChange={(e) => setReason(e.target.value)} />
            </div>
          )}
          <div className="space-y-1">
            <Label htmlFor={`${baseId}-typed`}>Type {change.id} to confirm</Label>
            <Input
              id={`${baseId}-typed`}
              value={typed}
              autoComplete="off"
              onChange={(e) => setTyped(e.target.value)}
            />
          </div>
          <div className="flex gap-2">
            <Button disabled={!canConfirm} onClick={confirm}>
              Confirm {actionLabel[pending].toLowerCase()}
            </Button>
            <Button variant="outline" onClick={close}>
              Cancel
            </Button>
          </div>
        </div>
      )}

      <div role="status" className="mt-3 text-sm">
        {result?.ok && <p>Decision recorded: {result.status?.replace(/_/g, " ")}.</p>}
        {result && !result.ok && (
          <p className="text-red-fg">
            {result.error?.code}: {result.error?.message}
          </p>
        )}
      </div>
    </section>
  );
}
