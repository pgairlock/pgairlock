-- +goose Up
ALTER TABLE projects ADD COLUMN version bigint NOT NULL DEFAULT 1 CHECK (version > 0);
ALTER TABLE projects ADD COLUMN deleted_at timestamptz;
