-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
CREATE TABLE sources (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    notebook_id     uuid NOT NULL REFERENCES notebooks (id) ON DELETE CASCADE,
    type            text NOT NULL CHECK (type IN ('pdf', 'url', 'text', 'youtube')),
    title           text NOT NULL DEFAULT '',
    original_ref    text,
    blob_key        text,
    status          text NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued', 'processing', 'ready', 'failed')),
    "error"         text,
    summary         text,
    key_topics      jsonb NOT NULL DEFAULT '[]'::jsonb,
    page_count      integer NOT NULL DEFAULT 0,
    char_count      integer NOT NULL DEFAULT 0,
    embedding_model text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE chunks (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id       uuid NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    position        integer NOT NULL,
    text            text NOT NULL,
    page            integer,
    char_start      integer NOT NULL,
    char_end        integer NOT NULL CHECK (char_end >= char_start),
    embedding       vector(384),
    embedding_model text,
    tsv             tsvector GENERATED ALWAYS AS (to_tsvector('english', text)) STORED,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chunks_source_position_unique UNIQUE (source_id, position)
);

-- Hybrid-retrieval indexes (build plan section 4): HNSW for cosine vector
-- search, GIN for full-text search, btree for per-source lookups.
CREATE INDEX chunks_embedding_hnsw_idx ON chunks USING hnsw (embedding vector_cosine_ops);
CREATE INDEX chunks_tsv_gin_idx ON chunks USING gin (tsv);
CREATE INDEX chunks_source_id_idx ON chunks (source_id);

-- +goose Down
DROP TABLE IF EXISTS chunks;
DROP TABLE IF EXISTS sources;
