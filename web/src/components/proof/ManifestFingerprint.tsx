import { shortSha } from "@/lib/utils";

export function ManifestFingerprint({ proofDigest, manifestSha }: { proofDigest: string; manifestSha: string }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
      <dt className="text-muted-foreground">Proof digest</dt>
      <dd className="font-mono" title={proofDigest}>
        <span aria-hidden="true">{shortSha(proofDigest)}</span>
        <span className="sr-only">{proofDigest}</span>
      </dd>
      <dt className="text-muted-foreground">Manifest</dt>
      <dd className="font-mono" title={manifestSha}>
        <span aria-hidden="true">{shortSha(manifestSha)}</span>
        <span className="sr-only">{manifestSha}</span>
      </dd>
    </dl>
  );
}
