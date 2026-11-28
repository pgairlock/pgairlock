# Test plan (risk-based)

| Risk (failure scenario) | Impact | Test layer | Status |
|---|---|---|---|
| A red or unchecked proof gets approved | critical | unit (policy) + integration (path) | planned |
| Developer or agent approves own change | critical | unit + authz integration | planned |
| User of team A reads or changes team B data (IDOR) | critical | authz integration (positive control on both accounts) | planned |
| Agent token mints a token, changes roles or budgets | critical | authz integration | planned |
| Probe error or timeout reported as a short stall | high | unit (verdict) | planned |
| Plain CREATE INDEX not detected as write stall | high | integration (rehearsal) | planned |
| Lock convoy behind long transaction not detected | high | integration (attack) | planned |
| Rollback does not restore schema, reported as restored | high | integration (attack) | planned |
| Edited migration keeps old approval | high | unit (manifest) + integration | planned |
| Migration comment steers the adversary to run SQL | high | integration (containment) | planned |
| Secret or internal reference committed | medium | hooks + CI | in place |

## Cookbook
<!-- grows after each phase: patterns that worked for testing this code base -->
