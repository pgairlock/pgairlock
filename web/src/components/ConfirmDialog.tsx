import { displayText } from "@/lib/display";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Button } from "@/components/ui/button";

export interface ConfirmDialogProps {
  title: string;
  /** What happens; read as the dialog's description. */
  children: ReactNode;
  confirmLabel: string;
  /** Rejecting keeps the dialog open and shows the error. */
  onConfirm: () => Promise<void>;
  onCancel: () => void;
  /** Extra fields (an edit form) between the description and the buttons. */
  body?: ReactNode;
  destructive?: boolean;
}

/**
 * A modal confirmation for deletes and edits: labelled, described, focus moves to Cancel (the safe
 * choice) when it opens, Escape cancels, Tab stays inside. The opener gets focus back when it closes.
 */
export function ConfirmDialog({ title, children, confirmLabel, onConfirm, onCancel, body, destructive = true }: ConfirmDialogProps) {
  const titleId = useId();
  const descId = useId();
  const ref = useRef<HTMLDivElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    cancelRef.current?.focus();
    return () => opener?.focus?.();
  }, []);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-foreground/40 p-4">
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={descId}
        className="w-full max-w-md space-y-4 rounded-lg border border-border bg-background p-5 text-foreground shadow-lg"
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.stopPropagation();
            onCancel();
          }
          if (e.key === "Tab" && ref.current) {
            const f = ref.current.querySelectorAll<HTMLElement>("button, input, select, textarea, a[href]");
            const first = f[0], last = f[f.length - 1];
            if (e.shiftKey && document.activeElement === first) (e.preventDefault(), last?.focus());
            else if (!e.shiftKey && document.activeElement === last) (e.preventDefault(), first?.focus());
          }
        }}
      >
        <h2 id={titleId} className="text-lg font-semibold">
          {displayText(title)}
        </h2>
        <p id={descId} className="text-sm">
          {children}
        </p>
        {body}
        {error && (
          <p role="alert" className="rounded-md border border-red-border bg-red-bg p-2 text-sm text-red-fg">
            {displayText(error)}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button ref={cancelRef} variant="outline" onClick={onCancel}>
            Cancel
          </Button>
          <Button
            variant={destructive ? "destructive" : "default"}
            disabled={busy}
            onClick={() => {
              setBusy(true);
              setError(null);
              onConfirm()
                .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
                .finally(() => setBusy(false));
            }}
          >
            {displayText(confirmLabel)}
          </Button>
        </div>
      </div>
    </div>
  );
}
