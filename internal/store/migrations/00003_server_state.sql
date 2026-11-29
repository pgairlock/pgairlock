-- The engine version the server last started with (approval spec, P-AC26).
-- On startup a different version makes every change with a proof stale.
-- +goose Up
CREATE TABLE server_state (
    id             integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    engine_version text NOT NULL,
    updated_at     timestamptz NOT NULL DEFAULT now()
);
