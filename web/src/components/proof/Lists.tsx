import { displayText } from "@/lib/display";
import type { Proof } from "@/schema";
import { EvidenceLinks } from "./EvidenceLinks";

export function NotCheckedList({ items }: { items: Proof["not_checked"] }) {
  return (
    <div>
      <p className="mb-2 text-xs text-muted-foreground">Informational. Never changes the verdict.</p>
      {items.length === 0 ? (
        <p className="text-sm">None reported.</p>
      ) : (
        <ul className="list-disc space-y-1 pl-5 text-sm">
          {items.map((n) => (
            <li key={n.what}>
              <span className="font-medium">{displayText(n.what)}</span>
              <span className="text-muted-foreground"> — {displayText(n.why)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function WarningsList({ items }: { items: Proof["warnings"] }) {
  return (
    <div>
      <p className="mb-2 text-xs text-muted-foreground">Informational. Never changes the verdict.</p>
      {items.length === 0 ? (
        <p className="text-sm">None reported.</p>
      ) : (
        <ul className="list-disc space-y-1 pl-5 text-sm">
          {items.map((w) => (
            <li key={w.what}>
              {displayText(w.what)} <EvidenceLinks ids={w.evidence} />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** Model notes: plain text only (React escapes), always after the evidence, never deciding anything. */
export function AiNotesList({ items }: { items: Proof["ai_notes"] }) {
  if (items.length === 0) return <p className="text-sm">No model notes.</p>;
  return (
    <ul className="space-y-1 text-sm">
      {items.map((n, i) => (
        <li key={i}>
          {displayText(n.text)} <EvidenceLinks ids={n.cites} />
        </li>
      ))}
    </ul>
  );
}
