// Writes dist/llms.txt (index of pages) and dist/llms-full.txt (all pages as Markdown)
// from src/content/docs after `astro build`.
import { readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("..", import.meta.url));
const docs = join(root, "src/content/docs");
const site = "https://pgairlock.github.io/pgairlock";

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : /\.mdx?$/.test(name) ? [p] : [];
  });
}

function parse(path) {
  const raw = readFileSync(path, "utf8");
  const m = /^---\n([\s\S]*?)\n---\n/.exec(raw);
  const fm = m ? m[1] : "";
  const field = (k) => {
    const f = new RegExp(`^${k}:\\s*(.*)$`, "m").exec(fm);
    return f ? f[1].trim().replace(/^"(.*)"$/, "$1") : "";
  };
  const slug = relative(docs, path).replace(/\.mdx?$/, "").replace(/(^|\/)index$/, "");
  const body = (m ? raw.slice(m[0].length) : raw).replace(/<!--[\s\S]*?-->\n*/g, "").trim();
  return { slug, title: field("title") || slug, description: field("description"), body };
}

const pages = walk(docs).map(parse).sort((a, b) => a.slug.localeCompare(b.slug));
const url = (slug) => `${site}/${slug ? slug + "/" : ""}`;

const index = [
  "# pgairlock",
  "",
  "> Rehearse Postgres migrations on a clone, attack them, and approve on a Change Proof. Agents can propose migrations; only proof ships. Every proof is evidence from this workload on this clone.",
  "",
  "## Pages",
  "",
  ...pages.map((p) => `- [${p.title}](${url(p.slug)})${p.description ? `: ${p.description}` : ""}`),
  "",
  `Full text: ${site}/llms-full.txt`,
  "",
].join("\n");

const full = pages.map((p) => `# ${p.title}\n\nSource: ${url(p.slug)}\n\n${p.body}\n`).join("\n---\n\n");

writeFileSync(join(root, "dist/llms.txt"), index);
writeFileSync(join(root, "dist/llms-full.txt"), full);
console.log(`llms: ${pages.length} pages → dist/llms.txt, dist/llms-full.txt`);
