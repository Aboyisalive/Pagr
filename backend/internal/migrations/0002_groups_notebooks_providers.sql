-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
CREATE TABLE groups (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE group_members (
    group_id   uuid NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       text NOT NULL DEFAULT 'member',
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);

CREATE TABLE notebooks (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    title           text NOT NULL DEFAULT '',
    instructions    text NOT NULL DEFAULT ''
                    CHECK (char_length(instructions) <= 2000),
    output_language text NOT NULL DEFAULT 'en',
    access_mode     text NOT NULL DEFAULT 'invite_only'
                    CHECK (access_mode IN ('invite_only', 'link')),
    archived_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Single source of truth for per-notebook roles (build plan section 2.2).
CREATE TABLE notebook_access (
    notebook_id uuid NOT NULL REFERENCES notebooks (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role        text NOT NULL CHECK (role IN ('owner', 'member', 'recipient')),
    added_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (notebook_id, user_id)
);

CREATE TABLE provider_connections (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider        text NOT NULL,
    kind            text NOT NULL CHECK (kind IN ('openrouter_oauth', 'api_key', 'local')),
    base_url        text,
    credential_enc  bytea,
    nonce           bytea,
    label           text NOT NULL DEFAULT '',
    last_used_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS provider_connections;
DROP TABLE IF EXISTS notebook_access;
DROP TABLE IF EXISTS notebooks;
DROP TABLE IF EXISTS group_members;
DROP TABLE IF EXISTS groups;
