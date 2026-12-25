// SPDX-License-Identifier: AGPL-3.0-only

package retrieval_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
)

// Phase 5A integration: hybrid retrieval against real Postgres +
// pgvector. Same DSN resolution and advisory lock as the db/httpapi
// harnesses (shared *_test database under PAGR_TEST_DATABASE_URL, else
// testcontainers; PAGR_SKIP_INTEGRATION_TESTS=1 skips).
func testDSN(t *testing.T) string {
	t.Helper()
	if os.Getenv("PAGR_SKIP_INTEGRATION_TESTS") == "1" {
		t.Skip("PAGR_SKIP_INTEGRATION_TESTS=1")
	}
	for _, name := range []string{"PAGR_TEST_DATABASE_URL", "TEST_DATABASE_URL"} {
		if dsn := os.Getenv(name); dsn != "" {
			parsed, err := url.Parse(dsn)
			require.NoError(t, err)
			require.Contains(t, strings.TrimPrefix(parsed.Path, "/"), "test",
				"%s must point at a disposable *_test database", name)
			return dsn
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "pgvector/pgvector:pg16",
			Env: map[string]string{
				"POSTGRES_USER": "pagr", "POSTGRES_PASSWORD": "pagr", "POSTGRES_DB": "pagr_test",
			},
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor: wait.ForAll(
				wait.ForListeningPort("5432/tcp").WithStartupTimeout(120*time.Second),
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).WithStartupTimeout(120*time.Second),
			),
		},
		Started: true,
	})
	if err != nil {
		t.Skipf("testcontainers unavailable (%v); set PAGR_TEST_DATABASE_URL", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = container.Terminate(ctx)
	})
	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	return fmt.Sprintf("postgres://pagr:pagr@%s:%s/pagr_test?sslmode=disable", host, port.Port())
}

// integrationLockKey must match internal/db and internal/httpapi.
const integrationLockKey int64 = 0x5041_4752_5453_5454 // "PAGRTEST"

func lockIntegrationDB(t *testing.T, dsn string) {
	t.Helper()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	ctx := context.Background()
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond)
	conn, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", integrationLockKey)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", integrationLockKey)
		_ = conn.Close()
		_ = sqlDB.Close()
	})
}

func basis(i int) []float32 {
	v := make([]float32, ingest.EmbeddingDim)
	v[i] = 1
	return v
}

// basisEmbedder always embeds the query as basis(0), so vector
// distance is fully controlled by the seeded child embeddings.
type basisEmbedder struct{}

func (basisEmbedder) Embed(_ context.Context, texts []string) (string, [][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = basis(0)
	}
	return "test-model", out, nil
}

func TestIntegrationHybridRetrieval(t *testing.T) {
	dsn := testDSN(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond)
	_, err = sqlDB.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	require.NoError(t, err)
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool, err := db.NewPool(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	q := db.New(pool)

	user, err := q.CreateUser(ctx, db.CreateUserParams{
		Email: "alice@example.com", PasswordHash: "hash",
		DisplayName: "Alice", UiLanguage: "en",
	})
	require.NoError(t, err)
	notebook, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
		OwnerID: user.ID, Title: "Biology", OutputLanguage: "en", AccessMode: "invite_only",
	})
	require.NoError(t, err)
	otherNotebook, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
		OwnerID: user.ID, Title: "Other", OutputLanguage: "en", AccessMode: "invite_only",
	})
	require.NoError(t, err)

	mkSource := func(notebookID pgtype.UUID, title string) db.Source {
		src, err := q.CreateSource(ctx, db.CreateSourceParams{
			NotebookID: notebookID, Type: "text", Title: title, Status: "ready",
			KeyTopics:      []byte(`[]`),
			EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
		})
		require.NoError(t, err)
		return src
	}
	mkChunk := func(src db.Source, notebookID pgtype.UUID, position int32, text string, vec []float32) db.Chunk {
		chunk, err := q.CreateChunk(ctx, db.CreateChunkParams{
			SourceID: src.ID, Position: position, Text: text,
			Page:      pgtype.Int4{Int32: position + 1, Valid: true},
			CharStart: position * 100, CharEnd: position*100 + int32(len(text)),
		})
		require.NoError(t, err)
		_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
			ChunkID: chunk.ID, SourceID: src.ID, NotebookID: notebookID,
			ChildIndex: 0, CharStart: chunk.CharStart, CharEnd: chunk.CharEnd,
			Embedding:      pgvector.NewVector(vec),
			EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
		})
		require.NoError(t, err)
		return chunk
	}

	cells := mkSource(notebook.ID, "Cells paper")
	known := mkChunk(cells, notebook.ID, 0,
		"Mitochondria produce ATP for the cell. Mitochondria and ATP production are central.",
		basis(0)) // exact vector match + FTS match
	vectorOnly := mkChunk(cells, notebook.ID, 1,
		"The energy currency of the cell is minted on folded inner membranes.",
		basis(0)) // exact vector match, no query terms for FTS
	_ = mkChunk(cells, notebook.ID, 2,
		"Photosynthesis converts sunlight into chemical energy in plants.",
		basis(1)) // far vector, no FTS match

	geology := mkSource(notebook.ID, "Geology notes")
	ftsHit := mkChunk(geology, notebook.ID, 0,
		"Ancient mitochondria-like bacteria and ATP chemistry appear in rock records.",
		basis(5)) // far vector, FTS match

	disabled := mkSource(notebook.ID, "Disabled notes")
	disabledChunk := mkChunk(disabled, notebook.ID, 0,
		"Mitochondria produce ATP: disabled source secret passage.",
		basis(0))
	_, err = q.SetSourceEnabled(ctx, db.SetSourceEnabledParams{ID: disabled.ID, Enabled: false})
	require.NoError(t, err)

	otherSource := mkSource(otherNotebook.ID, "Other notebook source")
	otherChunk := mkChunk(otherSource, otherNotebook.ID, 0,
		"Mitochondria produce ATP in another notebook entirely.",
		basis(0))

	svc := &retrieval.Service{Queries: q, Embedder: basisEmbedder{}}
	hits, err := svc.Search(ctx, retrieval.Params{
		NotebookID: notebook.ID, Query: "mitochondria ATP",
	})
	require.NoError(t, err)
	require.NotEmpty(t, hits)

	// The known passage (top of both legs) ranks first, with title,
	// page and offsets for citation.
	assert.Equal(t, known.ID, hits[0].ChunkID, "known passage must rank first")
	assert.Equal(t, "Cells paper", hits[0].SourceTitle)
	assert.Equal(t, int32(1), hits[0].Page.Int32)
	assert.Greater(t, hits[0].VectorRank, 0)
	assert.Greater(t, hits[0].FTSRank, 0)

	byID := map[pgtype.UUID]retrieval.Hit{}
	for _, h := range hits {
		byID[h.ChunkID] = h
	}
	// Disabled source and other notebook never leak in, even though
	// both are exact vector + FTS matches.
	assert.NotContains(t, byID, disabledChunk.ID, "disabled source must be excluded")
	assert.NotContains(t, byID, otherChunk.ID, "cross-notebook chunk must be excluded")
	// Both legs contribute: a vector-only and an FTS-matching hit.
	require.Contains(t, byID, vectorOnly.ID)
	assert.Equal(t, 0, byID[vectorOnly.ID].FTSRank)
	assert.Greater(t, byID[vectorOnly.ID].VectorRank, 0)
	require.Contains(t, byID, ftsHit.ID)
	assert.Greater(t, byID[ftsHit.ID].FTSRank, 0, "FTS leg must contribute the geology hit")
	assert.Equal(t, "Geology notes", byID[ftsHit.ID].SourceTitle)

	// Selected sources restrict retrieval.
	hits, err = svc.Search(ctx, retrieval.Params{
		NotebookID: notebook.ID, Query: "mitochondria ATP",
		SourceIDs: []pgtype.UUID{geology.ID},
	})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, ftsHit.ID, hits[0].ChunkID)

	// Explicitly selecting a disabled source still yields nothing:
	// toggled off means out of the context.
	hits, err = svc.Search(ctx, retrieval.Params{
		NotebookID: notebook.ID, Query: "mitochondria ATP",
		SourceIDs: []pgtype.UUID{disabled.ID},
	})
	require.NoError(t, err)
	assert.Empty(t, hits)

	// Cross-notebook isolation from the other side.
	hits, err = svc.Search(ctx, retrieval.Params{
		NotebookID: otherNotebook.ID, Query: "mitochondria ATP",
	})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, otherChunk.ID, hits[0].ChunkID)

	// Limit is honoured.
	hits, err = svc.Search(ctx, retrieval.Params{
		NotebookID: notebook.ID, Query: "mitochondria ATP", Limit: 1,
	})
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, known.ID, hits[0].ChunkID)

}
