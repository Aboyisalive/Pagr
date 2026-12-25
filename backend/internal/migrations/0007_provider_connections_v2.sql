-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Reshape provider_connections to the Phase 3 schema (build plan section 4,
-- AI integration plan sections 4 and 9): kind is the connection kind
-- (openrouter | meta | chatgpt_plan | api_key | local_endpoint), adapter is
-- the wire protocol (openai_chat | openai_responses | anthropic), and the
-- encrypted credential carries a key_id for rotation. The pre-Phase-3
-- `provider`/`kind` spellings (openrouter_oauth, local) are mapped onto the
-- new vocabulary before the old column is dropped.
ALTER TABLE provider_connections
    DROP CONSTRAINT IF EXISTS provider_connections_kind_check;

UPDATE provider_connections SET kind = 'openrouter' WHERE kind = 'openrouter_oauth';
UPDATE provider_connections SET kind = 'local_endpoint' WHERE kind = 'local';

ALTER TABLE provider_connections
    ADD CONSTRAINT provider_connections_kind_check
        CHECK (kind IN ('openrouter', 'meta', 'chatgpt_plan', 'api_key', 'local_endpoint')),
    ADD COLUMN adapter text NOT NULL DEFAULT 'openai_chat'
        CHECK (adapter IN ('openai_chat', 'openai_responses', 'anthropic')),
    ADD COLUMN default_model text,
    ADD COLUMN key_id text NOT NULL DEFAULT 'v1',
    ADD COLUMN meta jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN status text NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'needs_reconnect', 'disabled')),
    DROP COLUMN provider;

CREATE INDEX provider_connections_user_created_idx
    ON provider_connections (user_id, created_at);

-- +goose Down
DROP INDEX IF EXISTS provider_connections_user_created_idx;

ALTER TABLE provider_connections
    DROP CONSTRAINT IF EXISTS provider_connections_kind_check;

UPDATE provider_connections SET kind = 'openrouter_oauth' WHERE kind = 'openrouter';
UPDATE provider_connections SET kind = 'local' WHERE kind = 'local_endpoint';
UPDATE provider_connections SET kind = 'api_key' WHERE kind IN ('meta', 'chatgpt_plan');

ALTER TABLE provider_connections
    ADD CONSTRAINT provider_connections_kind_check
        CHECK (kind IN ('openrouter_oauth', 'api_key', 'local')),
    ADD COLUMN provider text NOT NULL DEFAULT '',
    DROP COLUMN adapter,
    DROP COLUMN default_model,
    DROP COLUMN key_id,
    DROP COLUMN meta,
    DROP COLUMN status;
