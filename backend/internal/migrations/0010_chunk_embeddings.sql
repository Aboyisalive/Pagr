-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Phase 4 fix (Instruction 009): parent chunks stay ~3,200 chars as
-- citation/context units, but they are no longer embedded. The
-- embedding model truncates inputs at 128 tokens, so a parent-sized
-- (3,200 char) embedding only ever saw the head of the chunk. Instead
-- each parent is sliced into ~450-char child sub-chunks and only the
-- children are embedded, into chunk_embeddings. Parent char anchors are
-- kept on chunks; child char_start/char_end are absolute offsets into
-- the same extracted text, so a hit lands inside its parent exactly.
--
-- Decision: drop chunks.embedding / chunks.embedding_model rather than
-- keep them for compatibility. No production data exists yet, and a
-- stale parent vector column would invite retrieval code to silently
-- reuse truncated parent embeddings (the exact bug this fixes).
-- sources.embedding_model is kept: it records which model embedded the
-- source's children.
CREATE TABLE chunk_embeddings (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    chunk_id        uuid NOT NULL REFERENCES chunks (id) ON DELETE CASCADE,
    source_id       uuid NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    notebook_id     uuid NOT NULL REFERENCES notebooks (id) ON DELETE CASCADE,
    child_index     integer NOT NULL,
    char_start      integer NOT NULL,
    char_end        integer NOT NULL CHECK (char_end >= char_start),
    embedding       vector(384),
    embedding_model text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT chunk_embeddings_chunk_child_unique UNIQUE (chunk_id, child_index)
);

CREATE INDEX chunk_embeddings_embedding_hnsw_idx
    ON chunk_embeddings USING hnsw (embedding vector_cosine_ops);
CREATE INDEX chunk_embeddings_chunk_id_idx
    ON chunk_embeddings (chunk_id);
CREATE INDEX chunk_embeddings_source_id_idx
    ON chunk_embeddings (source_id);
CREATE INDEX chunk_embeddings_notebook_id_idx
    ON chunk_embeddings (notebook_id);

ALTER TABLE chunks
    DROP COLUMN embedding,
    DROP COLUMN embedding_model;

-- +goose Down
ALTER TABLE chunks
    ADD COLUMN embedding vector(384),
    ADD COLUMN embedding_model text;

CREATE INDEX chunks_embedding_hnsw_idx ON chunks USING hnsw (embedding vector_cosine_ops);

DROP TABLE IF EXISTS chunk_embeddings;
