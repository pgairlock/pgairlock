// @ts-check
import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";

// Deployed to GitHub Pages at https://pgairlock.github.io/pgairlock/ once the repository is public.
export default defineConfig({
  site: "https://pgairlock.github.io",
  base: "/pgairlock",
  integrations: [
    starlight({
      title: "pgairlock",
      description: "Rehearse Postgres migrations on a clone, attack them, and approve on a Change Proof.",
      social: [{ icon: "github", label: "GitHub", href: "https://github.com/pgairlock/pgairlock" }],
      sidebar: [
        { label: "Start", items: [{ slug: "index", label: "Overview" }, { slug: "quickstart" }, { slug: "how-it-works" }] },
        { label: "Guides", items: [{ slug: "github-action" }, { slug: "mcp" }] },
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
