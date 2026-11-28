# Security checklist

- Threat model updated in `security-notes.md` when trust boundaries change (STRIDE).
- New endpoint: authn, team scoping, role check, agent-token scope, audit log entry.
- New database role or grant: least privilege, documented.
- LLM call: only schema, migration SQL and scenario catalog are sent; no row data, no DSN; output validated against a strict schema.
- Untrusted text (migration SQL, comments, PR text): sanitized, never executed outside templates, never able to change workflow state.
