// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvector_go "github.com/pgvector/pgvector-go"
)

// ReplaceSourceChunksChild is one embedded child row to insert under a
// parent chunk. CharStart/CharEnd are absolute offsets into the source's
// extracted text (the same anchor space as the parent chunk).
type ReplaceSourceChunksChild struct {
	ChildIndex     int32
	CharStart      int32
	CharEnd        int32
	Embedding      pgvector_go.Vector
	EmbeddingModel pgtype.Text
}

// ReplaceSourceChunksChunk is one parent chunk and its child embeddings.
type ReplaceSourceChunksChunk struct {
	Position  int32
	Text      string
	Page      pgtype.Int4
	CharStart int32
	CharEnd   int32
	Children  []ReplaceSourceChunksChild
}

// ReplaceSourceChunksParams atomically replaces a source's chunks and
// child embeddings and marks the source ready with the ingest metadata.
type ReplaceSourceChunksParams struct {
	SourceID         pgtype.UUID
	NotebookID       pgtype.UUID
	Title            string
	PageCount        int32
	CharCount        int32
	EmbeddingModel   pgtype.Text
	ExtractedBlobKey pgtype.Text
	Chunks           []ReplaceSourceChunksChunk
}

// ReplaceSourceChunks deletes the source's existing chunks (cascading
// to their child embeddings) and inserts the new parents, children and
// ready metadata in a single transaction, so a failed or retried ingest
// never leaves partial or duplicated chunks behind: either the whole
// replacement commits or the previous state is untouched.
//
// Transaction handling: when these Queries wrap a *pgxpool.Pool the
// method begins and commits its own transaction. When they already wrap
// a pgx.Tx (via WithTx) it runs inside the caller's transaction and
// leaves commit/rollback to the caller.
func (q *Queries) ReplaceSourceChunks(ctx context.Context, arg ReplaceSourceChunksParams) error {
	txQueries := q
	var tx pgx.Tx
	if pool, ok := q.db.(*pgxpool.Pool); ok {
		var err error
		tx, err = pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("replace source chunks: begin tx: %w", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		txQueries = q.WithTx(tx)
	}

	if err := txQueries.DeleteChunksBySource(ctx, arg.SourceID); err != nil {
		return fmt.Errorf("replace source chunks: delete previous chunks: %w", err)
	}
	for _, chunk := range arg.Chunks {
		parent, err := txQueries.CreateChunk(ctx, CreateChunkParams{
			SourceID:  arg.SourceID,
			Position:  chunk.Position,
			Text:      chunk.Text,
			Page:      chunk.Page,
			CharStart: chunk.CharStart,
			CharEnd:   chunk.CharEnd,
		})
		if err != nil {
			return fmt.Errorf("replace source chunks: insert parent chunk %d: %w", chunk.Position, err)
		}
		for _, child := range chunk.Children {
			if _, err := txQueries.CreateChunkEmbedding(ctx, CreateChunkEmbeddingParams{
				ChunkID:        parent.ID,
				SourceID:       arg.SourceID,
				NotebookID:     arg.NotebookID,
				ChildIndex:     child.ChildIndex,
				CharStart:      child.CharStart,
				CharEnd:        child.CharEnd,
				Embedding:      child.Embedding,
				EmbeddingModel: child.EmbeddingModel,
			}); err != nil {
				return fmt.Errorf("replace source chunks: insert child %d of chunk %d: %w", child.ChildIndex, chunk.Position, err)
			}
		}
	}
	if _, err := txQueries.SetSourceIngested(ctx, SetSourceIngestedParams{
		ID:               arg.SourceID,
		Title:            arg.Title,
		PageCount:        arg.PageCount,
		CharCount:        arg.CharCount,
		EmbeddingModel:   arg.EmbeddingModel,
		ExtractedBlobKey: arg.ExtractedBlobKey,
	}); err != nil {
		return fmt.Errorf("replace source chunks: mark source ingested: %w", err)
	}

	if tx != nil {
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("replace source chunks: commit: %w", err)
		}
	}
	return nil
}
