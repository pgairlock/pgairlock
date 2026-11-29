-- +goose Up
ALTER TABLE runs ADD COLUMN last_heartbeat_at timestamptz;
-- Pre-upgrade runs use started_at until their first heartbeat.
