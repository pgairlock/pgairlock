import { displayText } from "@/lib/display";
import type { Attack } from "@/schema";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { AttackStatusBadge } from "./StatusBadge";
import { EvidenceLinks } from "./EvidenceLinks";

export interface ReportParts {
  tried: string;
  expected: string;
  got: string;
}

/**
 * Splits a code-generated report "<tried>, expected <y>, got <z>." into its parts.
 * Also accepts ", but <z>" as the "got" separator. Returns null when the report does not follow the form.
 */
export function splitReport(report: string): ReportParts | null {
  const e = report.indexOf(", expected ");
  if (e < 0) return null;
  const rest = report.slice(e + ", expected ".length);
  const m = /, (got|but) /.exec(rest);
  if (!m) return null;
  const tried = report.slice(0, e).replace(/^Tried\s+/i, "");
  const expected = rest.slice(0, m.index);
  const got = rest.slice(m.index + m[0].length).replace(/\.$/, "");
  if (!tried || !expected || !got) return null;
  return { tried, expected, got };
}

export function AttackCard({ attack }: { attack: Attack }) {
  const parts = splitReport(attack.report);
  const params = Object.entries(attack.params);
  return (
    <Card>
      <CardHeader className="flex-row items-start justify-between gap-2">
        <div>
          <CardTitle>
            <span className="font-mono">{displayText(attack.id)}</span>
          </CardTitle>
          <p className="text-xs text-muted-foreground">
            {attack.origin === "catalog" ? "Catalog attack" : "Adversary-chosen parameters"} · checks{" "}
            <span className="font-mono break-all">{displayText(attack.invariant)}</span>
          </p>
        </div>
        <AttackStatusBadge status={attack.status} />
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {parts ? (
          <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-1">
            <dt className="font-medium">Tried</dt>
            <dd>{displayText(parts.tried)}</dd>
            <dt className="font-medium">Expected</dt>
            <dd>{displayText(parts.expected)}</dd>
            <dt className="font-medium">Got</dt>
            <dd>{displayText(parts.got)}</dd>
          </dl>
        ) : (
          <p>
            <span className="font-medium">Report: </span>
            {displayText(attack.report)}
          </p>
        )}
        {params.length > 0 && (
          <p className="text-xs text-muted-foreground">
            Parameters:{" "}
            {params.map(([k, v]) => (
              <span key={k} className="mr-2 font-mono">
                {displayText(k)}={Array.isArray(v) ? v.join(",") : String(v)}
              </span>
            ))}
          </p>
        )}
        <p className="text-xs">
          Evidence: <EvidenceLinks ids={attack.evidence} />
        </p>
      </CardContent>
    </Card>
  );
}
