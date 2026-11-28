# Console E2E

Browser tests of the console against the real REST API.

| Path | Runner | What |
|---|---|---|
| `tests/*.e2e.ts` | [e2e](https://e2e.com) (`npx e2e run`) | User paths: sign-in per role (saved sessions), developer sees approve disabled with the reason, DBA approves with the typed confirmation, red proof cannot be approved, another team's change is a not-found page and absent from the queue. Deterministic locators only; no agent steps (they would call a model on every run). |
| `playwright/*.ts` | Playwright (`npx playwright test`) | `storageState` per role, axe scan of the change page (no serious or critical violations), screen recording of the approval flow (video; CI converts it to a GIF). |
| `server/` | Go, build tags `e2etest webdist` | Test server: real API and embedded console, fake rehearsal engine (verdict from a `-- e2e:verdict=` comment), seeded teams. Never `pgairlock serve`. |

## Run locally
```
pnpm --dir web install && pnpm --dir web build
go build -tags 'e2etest webdist' -o bin/e2e-server ./e2e/server
createdb pgairlock_e2e   # or: docker exec pgairlock-lab psql -U postgres -c 'CREATE DATABASE pgairlock_e2e'
E2E_PASSWORD=choose-a-password bin/e2e-server -database-url 'postgres://postgres:lab@127.0.0.1:55432/pgairlock_e2e?sslmode=disable' -seed-out e2e/.seed.json &
cd e2e && pnpm install && pnpm exec playwright install chromium
E2E_PASSWORD=choose-a-password pnpm e2e     # e2e runner, --strict-cache, telemetry off
E2E_PASSWORD=choose-a-password pnpm pw      # Playwright: axe and recording
```
The server needs a fresh database (it seeds teams, users and a project). `E2E_BASE_URL` overrides `http://127.0.0.1:8081`.
