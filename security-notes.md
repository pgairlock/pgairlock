# Security notes

_Living document. Final version before v0.1.0._

## Agent permissions (development)
- Coding agents work in this repository only, with a project hook that blocks writes containing denylisted internal references and edits to attack invariants and regression fixtures (`.claude/hooks/guard.sh`, tested in CI by `scripts/test-hooks.sh`).
- Agents cannot merge: direct `gh pr merge` is denied in `.claude/settings.json`; merges go through a maintainer gate (`scripts/merge-pr.sh`) that requires green checks and independent review.
- No production database exists in the agents' environment. The only database is the local lab container bound to `127.0.0.1`.

## Agent permissions (product)
- MCP is propose-only: no approve or apply tools. Agent tokens are scoped to propose, lint, rehearse, attack and read.

## Secrets
- Model API keys live in the developer's shell environment, never in the repository. CI uses GitHub secrets only where needed. Gitleaks runs in pre-commit and CI.

## Prompt injection
- _To be completed with the containment experiment results._

## Threat model (STRIDE)
- _To be completed._
