# Review: failure gallery, round 1
Date: 2026-12-01   Reviewer: independent reviewer (other model family)   Spec: `2026-12-01-failure-gallery.md`   Issue: #246

| # | Finding | Severity | Decision | Resolution |
|---|---|---|---|---|
| 1 | Cases cannot be created under `lab/regression/**`: the hook refuses every write there, new files included, and `gate-change` does not unblock the hook. | high | accepted | Own protected root `lab/gallery/**` with the attack-oracle rule (new case directory creatable, existing one sealed); hook and `check-gates.sh` change in the implementation PR under `gate-change`. G-AC6 rewritten. |
| 2 | "Sealed once merged" is weaker than claimed: adding an undo or query file to an existing case changes it without touching a protected file. | high | accepted | `files:` inventory in `case.yaml`; unlisted files rejected; an added file in an existing case directory is a gate change. G-AC3, G-AC6. |
| 3 | Overlap of the build window with probes does not make ATK-005b break: the stall can stay under budget and the attack holds. | high | accepted | `min_margin` per expected stall break, pass^3 on fresh clones for timing cases; cases without a stable margin stay page-only. |
| 4 | An attack id with status `broke` does not prove the incident's failure class (unrelated query error, other SQLSTATE). | high | accepted | Evidence per expected break (table, SQLSTATE, query id, margin). New G-AC3c with a negative test. |
| 5 | Rollback cases have no complete input contract; `queries/` is not wired to ATK-001. | medium | accepted | `undo` and `queries` per variant, `U2__fixed.sql` required with `U1`; passed explicitly. G-AC3. |
| 6 | Template recipes omit the probe prerequisites (integer `id`, sentinel row 0). | medium | accepted | Prerequisite check before rehearsal; page lists adaptations. G-AC3b. |
| 7 | Page freshness does not prove the proofs belong to the case. | medium | accepted | `provenance.json` and a provenance test against manifest inputs and case files. G-AC5. |
| 8 | Template reuse has no completeness or isolation contract. | medium | accepted | Golden-template rules: temporary build, `datallowconn = false`, recipe marker written last, lease-serialized builders. G-AC3d. |
| 9 | Schema does not enforce the guarantees (empty expectations, non-green fixed verdict). | medium | accepted | Schema constraints and negative tests in G-AC3. |
