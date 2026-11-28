# Backward compatibility

- **Proof schema** (`schema/proof.v1.json`): additive changes only within v1. Removing or renaming a field requires v2.
- **CLI**: flags and exit codes are stable once released. Deprecated flags keep working for one minor release.
- **REST API and MCP tools**: additive changes only. Tool and operation names are not renamed.
- **Console state database**: migrations are additive (expand/contract). A column is dropped only after a release in which nothing reads it.
