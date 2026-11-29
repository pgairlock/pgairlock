-- Per-token run limits (#33): a rehearsal run records the agent token that
-- started it, so the app can count a token's running and recent runs.
-- +goose Up
ALTER TABLE runs ADD COLUMN token_id bigint REFERENCES api_tokens (id);
CREATE INDEX runs_token_started ON runs (token_id, started_at);
