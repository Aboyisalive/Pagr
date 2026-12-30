// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// basisEmbedder embeds every query as basis(0) so the seeded chunk
// with a basis(0) child is the exact vector match.
type basisEmbedder struct{}

func (basisEmbedder) Embed(_ context.Context, texts []string) (string, [][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		v := make([]float32, ingest.EmbeddingDim)
		v[0] = 1
		out[i] = v
	}
	return "test-model", out, nil
}

// TestIntegrationRetrieveChunks covers POST /notebooks/{id}/retrieve:
// owner + recipient (ActionUse) success with citations, validation,
// cross-user 404, and 503 without an embedder.
func TestIntegrationRetrieveChunks(t *testing.T) {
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

	opts := httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		Embedder:   basisEmbedder{},
	}
	router := httpapi.NewRouter(opts)
	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}
	carol := &client{t: t, router: router}
	anon := &client{t: t, router: router}

	code, body := alice.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"alice@example.com","password":"not-a-real-password-test-fixture","display_name":"Alice"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Biology"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	notebookID := pgtype.UUID{Valid: true}
	require.NoError(t, notebookID.Scan(nb.ID))

	// Seed one ready source with a known passage.
	src, err := q.CreateSource(ctx, db.CreateSourceParams{
		NotebookID: notebookID, Type: "text", Title: "Cells paper", Status: "ready",
		KeyTopics:      []byte(`[]`),
		EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
	})
	require.NoError(t, err)
	chunk, err := q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: src.ID, Position: 0,
		Text:      "Mitochondria produce ATP for the cell.",
		Page:      pgtype.Int4{Int32: 4, Valid: true},
		CharStart: 0, CharEnd: 38,
	})
	require.NoError(t, err)
	vec := make([]float32, ingest.EmbeddingDim)
	vec[0] = 1
	_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: chunk.ID, SourceID: src.ID, NotebookID: notebookID,
		ChildIndex: 0, CharStart: 0, CharEnd: 38,
		Embedding:      pgvector.NewVector(vec),
		EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
	})
	require.NoError(t, err)

	retrieve := "/api/v1/notebooks/" + nb.ID + "/retrieve"
	code, body = alice.do(http.MethodPost, retrieve, `{"query":"mitochondria ATP"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	var resp struct {
		Query  string `json:"query"`
		Chunks []struct {
			ChunkID     string  `json:"chunk_id"`
			SourceTitle string  `json:"source_title"`
			Page        *int32  `json:"page"`
			Score       float64 `json:"score"`
			VectorRank  *int32  `json:"vector_rank"`
			FTSRank     *int32  `json:"fts_rank"`
		} `json:"chunks"`
		Context   string `json:"context"`
		Citations struct {
			Items []struct {
				N       int32  `json:"n"`
				ChunkID string `json:"chunk_id"`
				Quote   string `json:"quote"`
			} `json:"items"`
		} `json:"citations"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	require.Len(t, resp.Chunks, 1)
	assert.Equal(t, "Cells paper", resp.Chunks[0].SourceTitle)
	require.NotNil(t, resp.Chunks[0].Page)
	assert.Equal(t, int32(4), *resp.Chunks[0].Page)
	assert.Greater(t, resp.Chunks[0].Score, 0.0)
	require.NotNil(t, resp.Chunks[0].VectorRank)
	require.NotNil(t, resp.Chunks[0].FTSRank)
	assert.Contains(t, resp.Context, "[1] (Cells paper, page 4)")
	assert.Contains(t, resp.Context, "Mitochondria produce ATP")
	require.Len(t, resp.Citations.Items, 1)
	assert.Equal(t, int32(1), resp.Citations.Items[0].N)
	assert.Equal(t, resp.Chunks[0].ChunkID, resp.Citations.Items[0].ChunkID,
		"citation [1] must resolve to the retrieved chunk")

	// Selection text leads the context; on_device still answers.
	code, body = alice.do(http.MethodPost, retrieve,
		`{"query":"mitochondria","on_device":true,"selection":{"text":"selected passage here"}}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "selected passage here")

	// Validation.
	for _, bad := range []string{
		`{"query":""}`,
		`{"query":"   "}`,
		`{"query":"x","limit":0}`,
		`{"query":"x","limit":21}`,
		`{"query":"x","context_budget_chars":10}`,
	} {
		code, _ = alice.do(http.MethodPost, retrieve, bad)
		assert.Equal(t, http.StatusBadRequest, code, bad)
	}

	// Anonymous 401; a user with no access gets 404, never 403.
	code, _ = anon.do(http.MethodPost, retrieve, `{"query":"mitochondria"}`)
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = carol.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"carol@example.com","password":"not-a-real-carol-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code)
	code, _ = carol.do(http.MethodPost, retrieve, `{"query":"mitochondria"}`)
	assert.Equal(t, http.StatusNotFound, code)

	// Recipient role may retrieve (ActionUse).
	code, _ = bob.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"bob@example.com","password":"not-a-real-bob-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code)
	bobUser, err := q.GetUserByEmail(ctx, "bob@example.com")
	require.NoError(t, err)
	aliceUser, err := q.GetUserByEmail(ctx, "alice@example.com")
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: notebookID, UserID: bobUser.ID, Role: "recipient", AddedBy: aliceUser.ID,
	})
	require.NoError(t, err)
	code, body = bob.do(http.MethodPost, retrieve, `{"query":"mitochondria ATP"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Cells paper")

	// Without an embedder the endpoint is 503, not a panic/500.
	opts.Embedder = nil
	noEmbedder := &client{t: t, router: httpapi.NewRouter(opts), cookie: alice.cookie}
	code, _ = noEmbedder.do(http.MethodPost, retrieve, `{"query":"mitochondria"}`)
	assert.Equal(t, http.StatusServiceUnavailable, code)
}
