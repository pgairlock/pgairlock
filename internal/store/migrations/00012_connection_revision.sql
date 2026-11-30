-- +goose Up
-- Internal counters permit first-load repair without persisting DSN fingerprints in proofs.
ALTER TABLE connections ADD COLUMN dsn_revision bigint NOT NULL DEFAULT 0;
ALTER TABLE approvals ADD COLUMN connection_revision bigint NOT NULL DEFAULT 0;
