# Changelog

All notable changes are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [0.1.0] - 2026-11-29


### Added

- **engine:** Measurement spike: clone, read/write probes, scenarios (#55)
- **proof:** Proof contract, manifest, verdict and envelope (#41)
- **clone:** Fenced clone lease protocol and identifier quoting in clone and probe (#82)
- **policy:** Approval state machine and transactional store (#99)
- **engine:** Parser adapter, operation plan and lint registry with P0 rules (#64)
- **render,action:** Proof Markdown and SARIF renderers, composite GitHub Action (#62)
- Engine train (#65, #72, #74, #76, #81, #83, #85, #89, #90)
- API and console (#60, #61, #75, #84, #88, #91)
- MCP server (#63)
- CLI, release, docs site and demo (#71, #77, #79, #87)
- Adversary and its wiring (#78, #80)

### Fixed

- **harness:** Trusted, distinct reviewer approvals and required checks in merge gate (#1)
- **harness:** Pre-commit export keeps staged paths so scanner allowlists apply (#93)
- **harness:** Merge gate evaluates only the latest run of each check (#92)
- **harness:** Merge gate polls while GitHub mergeability is UNKNOWN (#94)
- **ci:** Spike timing tests informational, clone drop survives open connections (#96)
- **harness:** Merge gate retargets stacked PRs before deleting the head branch (#100)
- **harness:** One Codex review is the merge gate for every change (#103)
- **store:** An unconfigured budget keeps the engine default in the manifest

### Documentation

- Statement_understood and the plan's understanding rules (#104)

### Specifications

- Rehearsal, attacks, approval, authz, injection containment (#54)
- **approval:** Draft edit and delete, DSN-edit revocation, budget delete (#95)

### Tests

- **store:** RED test: an unconfigured budget keeps the engine default

### Maintenance

- Bootstrap repository harness

