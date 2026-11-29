-- +goose Up
ALTER TABLE change_requests ADD COLUMN expected_transformations jsonb NOT NULL DEFAULT '[]'::jsonb;
