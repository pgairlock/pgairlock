# Web console (React + Vite + shadcn/ui)

The DBA console: change queue, change request detail with the Change Proof, and the decision panel. Design rules: `docs/design-system.md`.

## Stack
Vite, React, TypeScript (strict), Tailwind CSS v4, shadcn/ui components kept as local source in `src/components/ui/` (no runtime registry), TanStack Router and TanStack Query, Vitest + Testing Library. Package manager: pnpm (version pinned in `package.json`).

## Commands
```
pnpm install --frozen-lockfile
pnpm dev            # http://localhost:5173 (append ?as=dba | dba-author | developer to switch fixture viewer)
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
| `src/api/` | `Api` interface, fixtures implementation (in memory). The REST client replaces it later. |
| `src/components/proof/` | Design-system components (VerdictBadge, ObservationTable, AttackCard, DecisionPanel, …). |
| `src/routes/` | Login shell, change queue, change request detail. |
| `src/styles/tokens.css` | Design tokens (light and dark). `src/test/contrast.test.ts` checks contrast ≥ 4.5:1. |

The decision panel explains why an action is disabled; the server remains the authority on every rule.
