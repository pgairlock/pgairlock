import { displayText } from "@/lib/display";
import type { ReactNode } from "react";
import { Inbox, OctagonX } from "lucide-react";
import { Button } from "@/components/ui/button";

export function EmptyState({ title, children, action }: { title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-border p-8 text-center">
      <Inbox aria-hidden="true" className="size-6 text-muted-foreground" />
      <h2 className="text-base font-semibold">{displayText(title)}</h2>
      {children && <p className="text-sm text-muted-foreground">{children}</p>}
      {action}
    </div>
  );
}

export function ErrorState({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div role="alert" className="flex flex-col items-start gap-2 rounded-lg border border-red-border bg-red-bg p-4 text-red-fg">
      <p className="flex items-center gap-2 font-medium">
        <OctagonX aria-hidden="true" className="size-4" /> Could not load: {displayText(message)}
      </p>
      {onRetry && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          Retry
        </Button>
      )}
    </div>
  );
}
