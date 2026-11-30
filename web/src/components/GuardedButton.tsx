import { displayText } from "@/lib/display";
import { useId } from "react";
import { Button, type ButtonProps } from "@/components/ui/button";
import type { ActionState } from "@/lib/decision";

/**
 * A button whose availability comes from an ActionState. When disabled it stays focusable
 * (`aria-disabled`) and its visible reason is linked with `aria-describedby` (design system rule).
 */
export function GuardedButton({ state, onClick, children, ...props }: ButtonProps & { state: ActionState }) {
  const reasonId = useId();
  return (
    <span className="inline-flex flex-col items-start gap-1">
      <Button
        {...props}
        aria-disabled={!state.enabled}
        aria-describedby={state.enabled ? undefined : reasonId}
        onClick={(e) => {
          if (!state.enabled) {
            e.preventDefault();
            return;
          }
          onClick?.(e);
        }}
      >
        {children}
      </Button>
      {!state.enabled && (
        <span id={reasonId} className="text-xs text-muted-foreground">
          {displayText(state.reason)}
        </span>
      )}
    </span>
  );
}
