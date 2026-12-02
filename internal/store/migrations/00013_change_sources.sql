-- +goose Up
-- A change request carries either migration_files (single pgairlock files) or
-- a migration source: a tool's layout sent as files (migration sources spec).
CREATE TABLE change_sources (
    cr_id        bigint PRIMARY KEY REFERENCES change_requests (id),
    tool         text NOT NULL,
    tool_version text NOT NULL DEFAULT '',
    pending      text NOT NULL DEFAULT '',
    prisma_parse text NOT NULL DEFAULT '',
    dir          text NOT NULL DEFAULT ''
);

CREATE TABLE source_files (
    cr_id bigint NOT NULL REFERENCES change_sources (cr_id),
    path  text NOT NULL,
    sha   text NOT NULL,
    body  bytea NOT NULL,
    PRIMARY KEY (cr_id, path)
);
