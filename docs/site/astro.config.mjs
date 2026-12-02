// @ts-check
import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";
import { fileURLToPath } from "node:url";

// Deployed to GitHub Pages at https://pgairlock.github.io/pgairlock/ once the repository is public.
export default defineConfig({
  site: "https://pgairlock.github.io",
  base: "/pgairlock",
  // The landing page imports the diagrams from docs/assets (their canonical home), outside the site root.
  vite: {
    server: {
      fs: { allow: [fileURLToPath(new URL(".", import.meta.url)), fileURLToPath(new URL("../assets", import.meta.url))] },
    },
  },
  integrations: [
    starlight({
      title: "pgairlock",
      logo: { light: "./src/assets/wordmark.svg", dark: "./src/assets/wordmark-dark.svg", replacesTitle: true },
      favicon: "/favicon.svg",
      description: "Rehearse every Postgres migration on a clone, attack it, and approve only the proof.",
      social: [{ icon: "github", label: "GitHub", href: "https://github.com/pgairlock/pgairlock" }],
      sidebar: [
        { label: "Start", items: [{ slug: "index", label: "Overview" }, { slug: "quickstart" }, { slug: "how-it-works" }] },
        { label: "Guides", items: [{ slug: "github-action" }, { slug: "gitlab-ci" }, { slug: "mcp" }] },
        { label: "Failure gallery", items: [{ autogenerate: { directory: "gallery" } }] },
        {
          label: "Reference",
          items: [
            { slug: "reference/cli" },
            { slug: "reference/mcp-tools" },
            { label: "Lint rules", items: [{ autogenerate: { directory: "reference/rules" } }] },
            { label: "Attacks", items: [{ autogenerate: { directory: "reference/attacks" } }] },
          ],
        },
        { slug: "security" },
      ],
    }),
  ],
});
