/** Expose invisible format/control characters at render time, never in stored data.
 * LF/tab remain usable for SQL layout. React still handles HTML escaping.
 */
export function displayText<T extends string | number | null | undefined>(value: T): T {
  if (typeof value !== "string") return value;
  return value.replace(/[\p{Cf}\u0000-\u0008\u000B-\u001F\u007F-\u009F]/gu,
    (c) => `\\u{${c.codePointAt(0)!.toString(16).toUpperCase()}}`) as T;
}
