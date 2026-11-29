-- Idle session expiry (#5): a session is refused once it has gone unused for
-- longer than the configured idle window. Existing sessions start their idle
-- window at migration time.
-- +goose Up
ALTER TABLE sessions ADD COLUMN last_seen_at timestamptz NOT NULL DEFAULT now();
