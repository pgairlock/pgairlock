-- Console state (contract §9, approval and authz specs). Migrations are additive: never edit a shipped file.
-- +goose Up

CREATE TABLE users (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email         text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    disabled_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE teams (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE memberships (
    user_id    bigint NOT NULL REFERENCES users (id),
    team_id    bigint NOT NULL REFERENCES teams (id),
    role       text NOT NULL CHECK (role IN ('developer', 'dba')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, team_id)
);

CREATE TABLE projects (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    team_id    bigint NOT NULL REFERENCES teams (id),
    name       text NOT NULL,
    inputs_rev bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (team_id, name)
);

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE connections (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id        bigint NOT NULL REFERENCES projects (id),
    env               text NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('lab_golden', 'lab_target', 'other')),
    dsn_enc           bytea NOT NULL,
    dsn_masked        text NOT NULL,
    system_identifier text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, env)
);

CREATE TABLE lock_budgets (
    project_id bigint NOT NULL REFERENCES projects (id),
    invariant  text NOT NULL,
    budget_ms  integer NOT NULL CHECK (budget_ms >= 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, invariant)
);

CREATE TABLE api_tokens (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id   bigint NOT NULL REFERENCES users (id),
    project_id bigint NOT NULL REFERENCES projects (id),
    scope      text NOT NULL CHECK (scope IN ('human', 'agent:propose')),
    name       text NOT NULL DEFAULT '',
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE change_requests (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id   bigint NOT NULL REFERENCES projects (id),
    title        text NOT NULL DEFAULT '',
    author_user  bigint REFERENCES users (id),
    author_token bigint REFERENCES api_tokens (id),
    author_owner bigint NOT NULL REFERENCES users (id),
    status       text NOT NULL DEFAULT 'draft' CHECK (status IN (
                     'draft', 'linted', 'rehearsed_red', 'rehearsed_amber', 'rehearsed_green',
                     'approved', 'approved_with_exception', 'rejected', 'deployed', 'stale')),
    version      bigint NOT NULL DEFAULT 1,
    manifest_sha text,
    proof_digest text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK ((author_user IS NULL) <> (author_token IS NULL))
);

CREATE TABLE migration_files (
    cr_id         bigint NOT NULL REFERENCES change_requests (id),
    kind          text NOT NULL CHECK (kind IN ('V', 'U')),
    name          text NOT NULL,
    sha           text NOT NULL,
    transactional boolean NOT NULL,
    body          bytea NOT NULL,
    PRIMARY KEY (cr_id, kind)
);

CREATE TABLE runs (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cr_id       bigint NOT NULL REFERENCES change_requests (id),
    kind        text NOT NULL,
    provider    text,
    model       text,
    config_sha  text,
    cost_usd    numeric,
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);

CREATE TABLE proofs (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cr_id             bigint NOT NULL REFERENCES change_requests (id),
    cr_version        bigint NOT NULL,
    proof_digest      text NOT NULL UNIQUE,
    manifest_sha      text NOT NULL,
    manifest          jsonb NOT NULL,
    verdict           text NOT NULL CHECK (verdict IN ('red', 'amber', 'green')),
    json              jsonb NOT NULL,
    inputs_rev        bigint NOT NULL,
    source_schema_sha text NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    stale_at          timestamptz
);

CREATE TABLE observations (
    proof_id bigint NOT NULL REFERENCES proofs (id),
    obs_id   text NOT NULL,
    json     jsonb NOT NULL,
    PRIMARY KEY (proof_id, obs_id)
);

CREATE TABLE approvals (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cr_id             bigint NOT NULL REFERENCES change_requests (id),
    proof_digest      text NOT NULL,
    manifest_sha      text NOT NULL,
    inputs_rev        bigint NOT NULL,
    environment_id    bigint REFERENCES connections (id),
    system_identifier text,
    from_schema_sha   text,
    approver          bigint NOT NULL REFERENCES users (id),
    decision          text NOT NULL CHECK (decision IN ('approved', 'approved_with_exception', 'rejected')),
    reason            text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    superseded_at     timestamptz,
    CHECK (decision = 'rejected' OR (environment_id IS NOT NULL AND system_identifier IS NOT NULL AND from_schema_sha IS NOT NULL))
);

CREATE TABLE idempotency_keys (
    principal  text NOT NULL,
    key        text NOT NULL,
    route      text NOT NULL,
    body_sha   text NOT NULL,
    response   jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (principal, key)
);

CREATE TABLE audit_log (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at            timestamptz NOT NULL DEFAULT now(),
    actor_user    bigint,
    actor_token   bigint,
    actor_kind    text NOT NULL CHECK (actor_kind IN ('user', 'token', 'admin_cli', 'system')),
    actor_name    text NOT NULL DEFAULT '',
    action        text NOT NULL,
    resource_kind text NOT NULL DEFAULT '',
    resource_id   text NOT NULL DEFAULT '',
    project_id    bigint,
    team_id       bigint,
    cr_id         bigint,
    before_status text,
    after_status  text,
    proof_digest  text,
    reason        text,
    result        text NOT NULL CHECK (result IN ('allowed', 'denied')),
    error_code    text,
    request_id    text
);

-- Append-only audit log (Z-AC12): no role may update or delete rows.
-- +goose StatementBegin
CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_log is append-only' USING ERRCODE = 'insufficient_privilege';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_log_no_update_delete BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();
CREATE TRIGGER audit_log_no_truncate BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
REVOKE UPDATE, DELETE, TRUNCATE ON audit_log FROM PUBLIC;
