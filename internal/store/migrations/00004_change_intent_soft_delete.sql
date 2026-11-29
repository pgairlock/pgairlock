-- Change requests carry an intent (why, in the author's words; not a manifest
-- input) and drafts can be deleted. A delete is soft: audit_log.cr_id keeps
-- pointing at the row, and every read hides deleted rows (they answer 404).
-- +goose Up
ALTER TABLE change_requests ADD COLUMN intent text NOT NULL DEFAULT '' CHECK (char_length(intent) <= 2000);
ALTER TABLE change_requests ADD COLUMN deleted_at timestamptz;
-- A deleted change can only have been a draft (no proof, no approval).
ALTER TABLE change_requests ADD CONSTRAINT change_requests_deleted_draft
    CHECK (deleted_at IS NULL OR status IN ('draft', 'linted'));
