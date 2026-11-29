/** A line that is exactly the directive (surrounding whitespace allowed). */
const noTransaction = /^[ \t]*--[ \t]*pgairlock:no-transaction[ \t]*$/m;

/** False when the file carries `-- pgairlock:no-transaction` on its own line (as the CLI reads it). */
export function inferTransactional(sql: string): boolean {
  return !noTransaction.test(sql);
}

/** The picked or typed file name, or a default for the file kind. */
export function migrationName(kind: "V" | "U", name: string): string {
  const n = name.trim();
  return n === "" ? `${kind}1__change.sql` : n;
}
