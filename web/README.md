# Web console (React + Vite + shadcn/ui)

The DBA console: change queue, change request detail with the Change Proof, and the decision panel. Design rules: `docs/design-system.md`.

## Stack
Vite, React, TypeScript (strict), Tailwind CSS v4, shadcn/ui components kept as local source in `src/components/ui/` (no runtime registry), TanStack Router and TanStack Query, Vitest + Testing Library. Package manager: pnpm (version pinned in `package.json`).

## Commands
```
pnpm install --frozen-lockfile
pnpm dev            # http://localhost:5173/console/ against a local `pgairlock serve --insecure-cookies` (proxied; PGAIRLOCK_API overrides http://127.0.0.1:8080)
pnpm dev:fixtures   # same UI on the in-memory fixtures (append ?as=dba | dba-author | developer to switch viewer)
pnpm gen:api        # regenerate src/api/openapi.gen.ts from ../api/openapi.json (openapi-typescript)
pnpm typecheck
pnpm test
pnpm build
pnpm sync-schema    # copy ../schema/*.v1.json and proof examples into src/ (SCHEMA_DIR overrides the source)
pnpm gen:types      # regenerate src/schema/*.gen.ts with json-schema-to-typescript
pnpm screenshots    # static build + headless screenshots into .ai/prototypes/change-request/
```

## Layout
| Path | What |
|---|---|
| `src/schema/` | Copies of the public JSON Schemas and generated types (`*.gen.ts`, do not edit). |
| `src/fixtures/` | The schema's red, amber and green example proofs. |
| `src/api/` | `Api` interface; `http.ts` REST client (cookie session, CSRF header, envelope, idempotency keys) used by the app; `fixtures.ts` in-memory implementation for tests, the static preview and screenshots (`VITE_PGAIRLOCK_FIXTURES=1`); `openapi.gen.ts` generated types. |
| `public/theme.js` | Theme bootstrap before first paint; a file, not inline, so the CSP can forbid inline scripts. |
| `src/components/proof/` | Design-system components (VerdictBadge, ObservationTable, AttackCard, DecisionPanel, …). |
| `src/routes/` | Login shell, change queue, change request detail. |
| `src/styles/tokens.css` | Design tokens (light and dark). `src/test/contrast.test.ts` checks contrast ≥ 4.5:1. |

The decision panel explains why an action is disabled; the server remains the authority on every rule.
