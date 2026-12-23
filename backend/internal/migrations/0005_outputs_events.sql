-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
CREATE TABLE outputs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    notebook_id uuid NOT NULL REFERENCES notebooks (id) ON DELETE CASCADE,
    created_by  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind        text NOT NULL CHECK (kind IN ('summary', 'study_guide', 'faq', 'briefing')),
    title       text NOT NULL DEFAULT '',
    language    text NOT NULL DEFAULT 'en',
    payload     jsonb NOT NULL DEFAULT '{}'::jsonb,
    source_ids  uuid[] NOT NULL DEFAULT '{}',
    model       text,
    version     integer NOT NULL DEFAULT 1,
    status      text NOT NULL DEFAULT 'queued'
                CHECK (status IN ('queued', 'running', 'ready', 'failed')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Append-only behavioural log (build plan sections 1.1, 2.2).
CREATE TABLE events (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    notebook_id uuid REFERENCES notebooks (id) ON DELETE CASCADE,
    type        text NOT NULL,
    payload     jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS events;
DROP TABLE IF EXISTS outputs;
