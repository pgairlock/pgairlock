<!-- Copy to vX.Y.Z.md, replace every X.Y.Z and <…>, and delete this comment. Write "None." instead of removing a line of "Upgrade". -->
# pgairlock vX.Y.Z

**Agents can propose migrations. Only proof ships.**

<Two or three sentences: what this release lets people do.>

A proof is **evidence from this workload on this clone**, not a guarantee about production.

## Upgrade from v<previous>
- **Before you upgrade:** <steps, for example a backup of the state database>
- **Commands, configuration and API:** <what was renamed, removed or is now refused, with the old and the new form>
- **Verdicts:** <which migrations can now get another verdict, and why>
- **Proofs and state:** <whether existing proofs, approvals and the state database still work>
- **Lab:** <whether to run `pgairlock lab init --force`>
- **Going back:** <whether the previous version still works after the upgrade>

## What's in vX.Y.Z
### <Area>
- **<What changed for the user>** (#<PR>). <Details.>

## Limitations in vX.Y.Z
- <What this release does not do or measure.>

## Install
Download a binary for your platform from the assets below and check it against `checksums.txt`, or use the image `ghcr.io/pgairlock/pgairlock:X.Y.Z`. Then follow the [quickstart](https://pgairlock.github.io/pgairlock/quickstart/).

## Verify this release
Release archives and the container image carry build provenance attestations (`gh attestation verify`). Each archive comes with an SBOM.

Licensed under Apache-2.0.
