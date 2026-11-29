import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

/** Shortens a "sha256:<hex>" fingerprint for display; the full value stays available to callers. */
export function shortSha(sha: string, n = 12): string {
  const hex = sha.startsWith("sha256:") ? sha.slice(7) : sha;
  return `sha256:${hex.slice(0, n)}…`;
}
