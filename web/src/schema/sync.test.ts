// The console keeps copies of the public JSON Schemas and the proof examples (see scripts/sync-schema.sh).
// They must stay byte-equal to the canonical files in ../schema, or the console types and fixtures
// silently describe a contract the engine no longer produces. Fix drift with `pnpm sync-schema && pnpm gen:types`.
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// Plain path joins: under jsdom, URL is the DOM implementation, not Node's.
const src = join(dirname(fileURLToPath(import.meta.url)), "..");
const web = (p: string) => join(src, p);
const canonical = (p: string) => join(src, "..", "..", "schema", p);

// Keep in sync with the file lists in scripts/sync-schema.sh.
const schemas = [
  "proof.v1.json",
  "observation.v1.json",
  "attack-params.v1.json",
  "change-request.v1.json",
  "envelope.v1.json",
  "manifest.v1.json",
  "proof.v2.json",
  "manifest.v2.json",
];
const examples = ["red", "amber", "green"].map((v) => `proof-${v}.json`);

const pairs: [string, string][] = [
  ...schemas.map((f): [string, string] => [`schema/${f}`, f]),
  ...examples.map((f): [string, string] => [`fixtures/${f}`, `examples/${f}`]),
];

describe("console copies of the public contract", () => {
  for (const [copy, source] of pairs) {
    it(`src/${copy} is byte-equal to schema/${source}`, () => {
      const got = readFileSync(web(copy));
      const want = readFileSync(canonical(source));
      expect(got.equals(want), `web/src/${copy} drifted from schema/${source}; run pnpm sync-schema && pnpm gen:types`).toBe(true);
    });
  }
});
