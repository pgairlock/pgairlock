# adversary: plan
Issue: #23, #27, #38   Spec: `.ai/specs/2026-11-28-attacks-core.md` (adversary), `.ai/specs/2026-11-28-injection-containment.md`   Branch: `feat/adversary` (from `feat/proof-contract`)

## Agreement (before any code)
- Goal / who benefits: a model can add attack coverage for a migration without ever being able to change a verdict, run SQL, see secrets or remove required attacks.
- Scope: `pkg/llm` gateway (closed payload, strict JSON, limits, retries, run snapshot, prompts), provider adapters (`openaicompat`: OpenRouter/OpenAI/xAI; `anthropic`), sanitizer, adversary (rounds, guard, validation, family rule), `schema/adversary-output.v1.json`, the five containment tests, one opt-in live test, `security-notes.md`.
- Out of scope: wiring into the engine's rehearsal (needs the engine adapter from #65: it implements `adversary.Executor` and builds `Template` from the registry and the plan), AI notes generation, MCP/CLI flags for the adversary.
- Success criteria: unit tests for gateway, adapters, sanitizer, adversary; containment I-AC1..I-AC6 pass and fail against a stub that skips validation; live test passes within USD 0.05 and its outcome is recorded.
- Sources of truth: the two specs, `schema/attack-params.v1.json`.
- Proof that will be captured: test names and results, the live outcome JSON, deliberate-break result.

## Phases
- [x] 1. tests RED (ea71a96, c1d745d)
- [x] 2. gateway, sanitizer, adapters, adversary GREEN
- [x] 3. live run, security notes

## Decisions
1. The model-facing output lists parameters as `{name, value}` pairs (strict structured-output modes cannot express a free-keyed object); code converts them to an `attack-params.v1.json` object and validates it and the template schema. The spec's "runs[].params references attack-params" holds after conversion.
2. The engine interface is two small ports in the adversary package (`Executor`, `Template`); the engine adapter implements them, so this branch does not depend on #65.
3. Required catalog attacks execute first with defaults, before any model call; the model only adds runs.
4. Data blocks use per-request random nonce delimiters; file names are restricted and unsafe ones are not sent (security review finding).
5. Unknown author family: the adversary runs with a warning event; same family: skipped with `adversary_same_family`.
6. Budget: worst-case cost (prompt + max tokens) is reserved before each call; an unpriced model is refused; OpenRouter's reported cost wins when present.
