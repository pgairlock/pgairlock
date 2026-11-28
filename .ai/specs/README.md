# Specs

One file per story: `YYYY-MM-DD-<slug>.md`. Implemented specs move to `implemented/`. Review notes live in `reviews/<slug>.md`: each finding marked accepted or rejected, with the reason.

## Template
```
# <Title>
Status: draft | reviewed | approved | implemented
Date: YYYY-MM-DD   Issue: #N   Related: …   Extends: …   Supersedes: …

## TLDR
## Problem
## Scope / Out of scope
## Proposed solution
## Contracts (schemas, API, CLI, MCP)
## Data model
## Invariants and acceptance criteria (Given/When/Then, mark negative cases)
## Risks and impact
## Test plan (which tests prove which criterion; RED first)
## What this does not prove
## Changelog
```
