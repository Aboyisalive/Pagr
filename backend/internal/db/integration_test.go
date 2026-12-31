// SPDX-License-Identifier: AGPL-3.0-only

package db_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// Integration harness (build plan section 8): a real Postgres with pgvector,
// migrations applied from scratch, rolled back, and re-applied; one row
// inserted and read back for every table in section 4.
//
// DSN resolution:
//  1. PAGR_TEST_DATABASE_URL (or TEST_DATABASE_URL) if set. This is the
//     local fallback (e.g. a `podman run` pgvector Postgres) and must point
//     at a disposable database whose name contains "test" — the test drops
//     and recreates the public schema.
//  2. Otherwise testcontainers starts pgvector/pgvector:pg16 (CI). If no
//     container runtime is reachable the test skips with instructions.
//  3. PAGR_SKIP_INTEGRATION_TESTS=1 always skips (used by the unit-test CI
//     job; the dedicated integration job runs this test).
func testDatabaseURL(t *testing.T) string {
	t.Helper()
	if os.Getenv("PAGR_SKIP_INTEGRATION_TESTS") == "1" {
		t.Skip("PAGR_SKIP_INTEGRATION_TESTS=1")
	}
	for _, name := range []string{"PAGR_TEST_DATABASE_URL", "TEST_DATABASE_URL"} {
		if dsn := os.Getenv(name); dsn != "" {
			parsed, err := url.Parse(dsn)
			require.NoError(t, err, "%s is not a URL", name)
			dbName := strings.TrimPrefix(parsed.Path, "/")
			require.Contains(t, dbName, "test",
				"%s database %q must be a disposable *_test database (the test drops schema public)", name, dbName)
			return dsn
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "pgvector/pgvector:pg16",
			Env: map[string]string{
				"POSTGRES_USER":     "pagr",
				"POSTGRES_PASSWORD": "pagr",
				"POSTGRES_DB":       "pagr_test",
			},
			ExposedPorts: []string{"5432/tcp"},
			// The postgres image logs "ready to accept connections" once
			// for its temporary init server and again for the real one.
			WaitingFor: wait.ForAll(
				wait.ForListeningPort("5432/tcp").WithStartupTimeout(120*time.Second),
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).WithStartupTimeout(120*time.Second),
			),
		},
		Started: true,
	})
	if err != nil {
		t.Skipf("testcontainers unavailable (%v); start a pgvector Postgres and set PAGR_TEST_DATABASE_URL", err)
	}
	t.Cleanup(func() {
		terminateCtx, terminateCancel := context.WithTimeout(context.Background(), time.Minute)
		defer terminateCancel()
		_ = container.Terminate(terminateCtx)
	})

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	return fmt.Sprintf("postgres://pagr:pagr@%s:%s/pagr_test?sslmode=disable", host, port.Port())
}

// integrationLockKey serialises integration tests that share one database.
// It must match the key in internal/httpapi/integration_test.go: `go test
// ./...` runs the db and httpapi test binaries concurrently, so with
// PAGR_TEST_DATABASE_URL set (one shared *_test database) they otherwise
// race their DROP SCHEMA public CASCADE resets and deadlock (SQLSTATE
// 40P01) — removing t.Parallel would not help, as there is none and the
// parallelism is across packages. The lock is session-scoped on a pinned
// connection, so it blocks until the holder's test finishes and Postgres
// releases it automatically if that session dies. With testcontainers
// each test has its own database, so the lock is uncontended there.
// Call exactly once per integration test, before any schema reset.
const integrationLockKey int64 = 0x5041_4752_5453_5454 // "PAGRTEST"

func lockIntegrationDB(t *testing.T, dsn string) {
	t.Helper()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	ctx := context.Background()
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond, "database should become pingable before acquiring integration lock")
	conn, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", integrationLockKey)
	require.NoError(t, err, "acquire integration test lock")
	t.Cleanup(func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockKey)
		_ = conn.Close()
		_ = sqlDB.Close()
	})
}

func resetSchema(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	_, err := sqlDB.ExecContext(context.Background(),
		"DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	require.NoError(t, err, "reset public schema")
}

func tableNames(t *testing.T, sqlDB *sql.DB) []string {
	t.Helper()
	rows, err := sqlDB.QueryContext(context.Background(),
		"SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY tablename")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	names := []string{}
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	return names
}

func newPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	pool, err := db.NewPool(context.Background(), dsn)
	require.NoError(t, err)
	return pool
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }

func TestIntegrationMigrationsAndQueries(t *testing.T) {
	dsn := testDatabaseURL(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()

	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()
	// A containerised Postgres can briefly accept then drop connections
	// while it finishes initialise-then-restart; wait for a stable ping.
	require.Eventually(t, func() bool {
		return sqlDB.PingContext(ctx) == nil
	}, 60*time.Second, 500*time.Millisecond, "database should become pingable")

	// Start from an empty schema so "applies from scratch" is literal,
	// including when reusing a local podman Postgres across runs.
	resetSchema(t, sqlDB)

	require.NoError(t, migrations.Up(ctx, sqlDB))
	version, err := migrations.Version(ctx, sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(14), version)

	pool := newPool(t, dsn)
	require.NoError(t, migrations.UpRiver(ctx, pool))

	tables := tableNames(t, sqlDB)
	for _, want := range []string{
		"users", "sessions", "groups", "group_members", "notebooks",
		"notebook_access", "sources", "chunks", "chunk_embeddings",
		"notes", "highlights",
		"chats", "messages", "outputs", "provider_connections", "events",
		"recovery_codes",
		"river_job", "river_migration",
	} {
		assert.Contains(t, tables, want, "table %s should exist after migrations", want)
	}

	q := db.New(pool)
	insertAndReadEveryTable(t, ctx, q)

	// Roll River back, then goose to zero: no app tables or extensions left.
	require.NoError(t, migrations.DownRiver(ctx, pool))
	pool.Close()
	require.NoError(t, migrations.DownTo(ctx, sqlDB, 0))

	remaining := tableNames(t, sqlDB)
	for _, name := range remaining {
		assert.NotContains(t, []string{
			"users", "sessions", "groups", "group_members", "notebooks",
			"notebook_access", "sources", "chunks", "chunk_embeddings",
			"notes", "highlights", "recovery_codes",
			"chats", "messages", "outputs", "provider_connections", "events",
			"river_job",
		}, name, "table %s should be gone after rollback", name)
	}
	var extCount int
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		"SELECT count(*) FROM pg_extension WHERE extname IN ('vector','citext','pgcrypto')").Scan(&extCount))
	assert.Equal(t, 0, extCount, "extensions should be dropped by rollback")

	// Re-apply from scratch and sanity-check a read.
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool2 := newPool(t, dsn)
	require.NoError(t, migrations.UpRiver(ctx, pool2))
	q2 := db.New(pool2)

	user, err := q2.CreateUser(ctx, db.CreateUserParams{
		Email: "second-run@example.com", PasswordHash: "hash",
		DisplayName: "Second", UiLanguage: "en",
	})
	require.NoError(t, err)
	gotUser, err := q2.GetUser(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, user.ID, gotUser.ID)
	assert.Equal(t, "second-run@example.com", gotUser.Email)

	// Leave the (disposable) database empty for the next run.
	pool2.Close()
	resetSchema(t, sqlDB)
}

func insertAndReadEveryTable(t *testing.T, ctx context.Context, q *db.Queries) {
	t.Helper()

	// users (+ citext case-insensitive lookup)
	alice, err := q.CreateUser(ctx, db.CreateUserParams{
		Email: "alice@example.com", PasswordHash: "$argon2id$test",
		DisplayName: "Alice", UiLanguage: "en",
	})
	require.NoError(t, err)
	assert.True(t, alice.ID.Valid)
	byEmail, err := q.GetUserByEmail(ctx, "ALICE@EXAMPLE.COM")
	require.NoError(t, err)
	assert.Equal(t, alice.ID, byEmail.ID)

	bob, err := q.CreateUser(ctx, db.CreateUserParams{
		Email: "bob@example.com", PasswordHash: "hash",
		DisplayName: "Bob", UiLanguage: "fr",
	})
	require.NoError(t, err)

	// sessions
	session, err := q.CreateSession(ctx, db.CreateSessionParams{
		UserID: alice.ID, TokenHash: "token-hash-1",
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour).UTC(), Valid: true},
		UserAgent: text("integration-test"),
	})
	require.NoError(t, err)
	gotSession, err := q.GetSessionByTokenHash(ctx, "token-hash-1")
	require.NoError(t, err)
	assert.Equal(t, session.ID, gotSession.ID)

	// groups + group_members
	group, err := q.CreateGroup(ctx, db.CreateGroupParams{OwnerID: alice.ID, Name: "Study group"})
	require.NoError(t, err)
	member, err := q.CreateGroupMember(ctx, db.CreateGroupMemberParams{
		GroupID: group.ID, UserID: bob.ID, Role: "member",
	})
	require.NoError(t, err)
	assert.Equal(t, group.ID, member.GroupID)
	groupsForBob, err := q.ListGroupsForUser(ctx, bob.ID)
	require.NoError(t, err)
	require.Len(t, groupsForBob, 1)
	assert.Equal(t, group.ID, groupsForBob[0].ID)

	// notebooks + notebook_access
	notebook, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
		OwnerID: alice.ID, Title: "Biology", Instructions: "Explain simply",
		OutputLanguage: "en", AccessMode: "invite_only",
	})
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: notebook.ID, UserID: alice.ID, Role: "owner", AddedBy: alice.ID,
	})
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: notebook.ID, UserID: bob.ID, Role: "recipient", AddedBy: alice.ID,
	})
	require.NoError(t, err)
	notebooksForBob, err := q.ListNotebooksForUser(ctx, bob.ID)
	require.NoError(t, err)
	require.Len(t, notebooksForBob, 1)
	assert.Equal(t, notebook.ID, notebooksForBob[0].ID)
	gotNotebook, err := q.GetNotebook(ctx, notebook.ID)
	require.NoError(t, err)
	assert.Equal(t, "Biology", gotNotebook.Title)

	// provider_connections (Phase 3 schema: kind + adapter + key_id)
	connection, err := q.CreateProviderConnection(ctx, db.CreateProviderConnectionParams{
		UserID: alice.ID, Kind: "openrouter", Adapter: "openai_chat",
		BaseUrl:       text("https://openrouter.ai/api/v1"),
		DefaultModel:  text("test-model"),
		CredentialEnc: []byte("encrypted-credential"), Nonce: []byte("nonce-123456789012"),
		KeyID: "v1", Label: "main key", Meta: []byte(`{}`), Status: "active",
	})
	require.NoError(t, err)
	gotConnection, err := q.GetProviderConnection(ctx, connection.ID)
	require.NoError(t, err)
	assert.Equal(t, "openrouter", gotConnection.Kind)
	assert.Equal(t, "openai_chat", gotConnection.Adapter)
	assert.Equal(t, "v1", gotConnection.KeyID)
	assert.Equal(t, []byte("encrypted-credential"), gotConnection.CredentialEnc)

	// sources + chunks
	source, err := q.CreateSource(ctx, db.CreateSourceParams{
		NotebookID: notebook.ID, Type: "pdf", Title: "Cells paper",
		OriginalRef: text("cells.pdf"), BlobKey: text("sources/x/file.pdf"),
		Status: "ready", Summary: text("About cells."),
		KeyTopics: []byte(`["cells"]`), PageCount: 3, CharCount: 200,
		EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	assert.Equal(t, "ready", source.Status)

	// Parents carry no embedding since 0010; only children do.
	basis := func(i int) []float32 {
		v := make([]float32, 384)
		v[i] = 1
		return v
	}
	chunk1, err := q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: source.ID, Position: 0,
		Text:      "Photosynthesis converts sunlight into energy in plants.",
		Page:      pgtype.Int4{Int32: 1, Valid: true},
		CharStart: 0, CharEnd: 55,
	})
	require.NoError(t, err)
	require.True(t, chunk1.Tsv.Valid)
	var lexemes []string
	for _, lexeme := range chunk1.Tsv.Lexemes {
		lexemes = append(lexemes, lexeme.Word)
	}
	assert.Contains(t, lexemes, "photosynthesi")

	chunk2, err := q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: source.ID, Position: 1,
		Text:      "Mitochondria produce ATP for the cell.",
		Page:      pgtype.Int4{Int32: 2, Valid: true},
		CharStart: 56, CharEnd: 94,
	})
	require.NoError(t, err)

	gotChunk, err := q.GetChunk(ctx, chunk1.ID)
	require.NoError(t, err)
	assert.Equal(t, chunk1.ID, gotChunk.ID)

	// Child embeddings: chunk1.x has two children, chunk2 one.
	child1, err := q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: chunk1.ID, SourceID: source.ID, NotebookID: notebook.ID,
		ChildIndex: 0, CharStart: 0, CharEnd: 27,
		Embedding: pgvector.NewVector(basis(0)), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	assert.Len(t, child1.Embedding.Slice(), 384)
	_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: chunk1.ID, SourceID: source.ID, NotebookID: notebook.ID,
		ChildIndex: 1, CharStart: 28, CharEnd: 55,
		Embedding: pgvector.NewVector(basis(1)), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: chunk2.ID, SourceID: source.ID, NotebookID: notebook.ID,
		ChildIndex: 0, CharStart: 56, CharEnd: 94,
		Embedding: pgvector.NewVector(basis(1)), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	childrenOf1, err := q.ListChunkEmbeddingsByChunk(ctx, chunk1.ID)
	require.NoError(t, err)
	assert.Len(t, childrenOf1, 2)

	// Retrieval helper query: dedupes to parents (chunk1 once, best
	// child wins), ordered by the best child's distance.
	vectorHits, err := q.SearchParentChunksByVector(ctx, db.SearchParentChunksByVectorParams{
		LimitCount: 10, CandidateLimit: 100, EfSearch: 100,
		QueryEmbedding: pgvector.NewVector(basis(0)),
		NotebookID:     notebook.ID, SourceIds: []pgtype.UUID{},
	})
	require.NoError(t, err)
	require.Len(t, vectorHits, 2, "parents deduped: chunk1 once despite two children")
	assert.Equal(t, chunk1.ID, vectorHits[0].ChunkID)
	assert.Equal(t, child1.ID, vectorHits[0].ChildID)
	assert.Equal(t, int32(0), vectorHits[0].ChildIndex)
	assert.Equal(t, int32(0), vectorHits[0].ChildCharStart)
	assert.InDelta(t, 0.0, vectorHits[0].Distance, 1e-6)
	assert.Equal(t, chunk2.ID, vectorHits[1].ChunkID)

	// Disabled sources are excluded even with an exact-match child.
	disabledSource, err := q.CreateSource(ctx, db.CreateSourceParams{
		NotebookID: notebook.ID, Type: "text", Title: "Disabled",
		Status: "ready", KeyTopics: []byte(`[]`), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	_, err = q.SetSourceEnabled(ctx, db.SetSourceEnabledParams{ID: disabledSource.ID, Enabled: false})
	require.NoError(t, err)
	disabledChunk, err := q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: disabledSource.ID, Position: 0, Text: "Disabled exact match text.",
		CharStart: 0, CharEnd: 27,
	})
	require.NoError(t, err)
	_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: disabledChunk.ID, SourceID: disabledSource.ID, NotebookID: notebook.ID,
		ChildIndex: 0, CharStart: 0, CharEnd: 27,
		Embedding: pgvector.NewVector(basis(0)), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	vectorHits, err = q.SearchParentChunksByVector(ctx, db.SearchParentChunksByVectorParams{
		LimitCount: 10, CandidateLimit: 100, EfSearch: 100,
		QueryEmbedding: pgvector.NewVector(basis(0)),
		NotebookID:     notebook.ID, SourceIds: []pgtype.UUID{},
	})
	require.NoError(t, err)
	require.Len(t, vectorHits, 2, "disabled source must not leak into results")
	for _, hit := range vectorHits {
		assert.NotEqual(t, disabledSource.ID, hit.SourceID)
	}

	// Other notebooks are excluded by the denormalized notebook_id.
	otherNotebook, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
		OwnerID: alice.ID, Title: "Other", Instructions: "",
		OutputLanguage: "en", AccessMode: "invite_only",
	})
	require.NoError(t, err)
	otherSource, err := q.CreateSource(ctx, db.CreateSourceParams{
		NotebookID: otherNotebook.ID, Type: "text", Title: "Other source",
		Status: "ready", KeyTopics: []byte(`[]`), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	otherChunk, err := q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: otherSource.ID, Position: 0, Text: "Other notebook exact match.",
		CharStart: 0, CharEnd: 28,
	})
	require.NoError(t, err)
	_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: otherChunk.ID, SourceID: otherSource.ID, NotebookID: otherNotebook.ID,
		ChildIndex: 0, CharStart: 0, CharEnd: 28,
		Embedding: pgvector.NewVector(basis(0)), EmbeddingModel: text("test-model"),
	})
	require.NoError(t, err)
	vectorHits, err = q.SearchParentChunksByVector(ctx, db.SearchParentChunksByVectorParams{
		LimitCount: 10, CandidateLimit: 100, EfSearch: 100,
		QueryEmbedding: pgvector.NewVector(basis(0)),
		NotebookID:     notebook.ID, SourceIds: []pgtype.UUID{},
	})
	require.NoError(t, err)
	assert.Len(t, vectorHits, 2, "other notebook must not leak into results")
	vectorHits, err = q.SearchParentChunksByVector(ctx, db.SearchParentChunksByVectorParams{
		LimitCount: 10, CandidateLimit: 100, EfSearch: 100,
		QueryEmbedding: pgvector.NewVector(basis(0)),
		NotebookID:     otherNotebook.ID, SourceIds: []pgtype.UUID{otherSource.ID},
	})
	require.NoError(t, err)
	require.Len(t, vectorHits, 1)
	assert.Equal(t, otherChunk.ID, vectorHits[0].ChunkID)

	// Atomic replace: old parents/children are swapped wholesale.
	oldChunk1ID := chunk1.ID
	require.NoError(t, q.ReplaceSourceChunks(ctx, db.ReplaceSourceChunksParams{
		SourceID: source.ID, NotebookID: notebook.ID, Title: "Cells paper v2",
		PageCount: 3, CharCount: 94, EmbeddingModel: text("test-model"),
		ExtractedBlobKey: text("sources/x/extracted.json"),
		Chunks: []db.ReplaceSourceChunksChunk{
			{Position: 0, Text: chunk1.Text, Page: pgtype.Int4{Int32: 1, Valid: true},
				CharStart: 0, CharEnd: 55, Children: []db.ReplaceSourceChunksChild{
					{ChildIndex: 0, CharStart: 0, CharEnd: 55, Embedding: pgvector.NewVector(basis(0)), EmbeddingModel: text("test-model")},
				}},
			{Position: 1, Text: chunk2.Text, Page: pgtype.Int4{Int32: 2, Valid: true},
				CharStart: 56, CharEnd: 94, Children: []db.ReplaceSourceChunksChild{
					{ChildIndex: 0, CharStart: 56, CharEnd: 94, Embedding: pgvector.NewVector(basis(1)), EmbeddingModel: text("test-model")},
				}},
		},
	}))
	replacedChunks, err := q.ListChunksBySource(ctx, source.ID)
	require.NoError(t, err)
	require.Len(t, replacedChunks, 2)
	assert.NotEqual(t, oldChunk1ID, replacedChunks[0].ID, "replace must recreate parents, not append")
	replacedChildren, err := q.ListChunkEmbeddingsBySource(ctx, source.ID)
	require.NoError(t, err)
	assert.Len(t, replacedChildren, 2, "old children (3) replaced by new children (2)")
	replacedSource, err := q.GetSource(ctx, source.ID)
	require.NoError(t, err)
	assert.Equal(t, "ready", replacedSource.Status)
	assert.Equal(t, "Cells paper v2", replacedSource.Title)

	// Full-text search runs against the replacement rows: ReplaceSourceChunks
	// deleted the original chunk2 and recreated it under a new ID, so the
	// expected hit is replacedChunks[1] (position 1, the mitochondria text),
	// not the pre-replace chunk2.ID.
	ftsHits, err := q.SearchChunksByFullText(ctx, db.SearchChunksByFullTextParams{
		NotebookID: notebook.ID, SourceIds: []pgtype.UUID{source.ID},
		QueryText: "mitochondria ATP", LimitCount: 10,
	})
	require.NoError(t, err)
	require.NotEmpty(t, ftsHits)
	assert.Equal(t, replacedChunks[1].ID, ftsHits[0].ID)
	assert.Equal(t, int32(1), ftsHits[0].Position)
	assert.Equal(t, chunk2.Text, ftsHits[0].Text)
	assert.Equal(t, "Cells paper v2", ftsHits[0].SourceTitle)

	// chats + messages
	chat, err := q.CreateChat(ctx, db.CreateChatParams{
		NotebookID: notebook.ID, UserID: alice.ID, Title: "First chat",
	})
	require.NoError(t, err)
	message, err := q.CreateMessage(ctx, db.CreateMessageParams{
		ChatID: chat.ID, Role: "user", Content: "What is photosynthesis?",
		Citations: []byte(`[]`), ConnectionID: pgtype.UUID{},
		Model: text("test-model"), TokensIn: 5,
	})
	require.NoError(t, err)
	messages, err := q.ListMessagesByChat(ctx, chat.ID)
	require.NoError(t, err)
	require.Len(t, messages, 1)
	assert.Equal(t, message.ID, messages[0].ID)

	// notes (saved from the message above)
	note, err := q.CreateNote(ctx, db.CreateNoteParams{
		NotebookID: notebook.ID, AuthorID: alice.ID, Title: "Photosynthesis",
		Content: []byte(`{"type":"doc"}`), PlainText: "Photosynthesis converts sunlight",
		FromMessageID: message.ID,
	})
	require.NoError(t, err)
	gotNote, err := q.GetNote(ctx, note.ID)
	require.NoError(t, err)
	assert.Equal(t, message.ID, gotNote.FromMessageID)

	// highlights
	highlight, err := q.CreateHighlight(ctx, db.CreateHighlightParams{
		SourceID: source.ID, UserID: alice.ID, Color: "yellow",
		Anchor: []byte(`{"quote":"Photosynthesis converts","page":1}`),
		Note:   text("key definition"), Shared: false,
	})
	require.NoError(t, err)
	gotHighlight, err := q.GetHighlight(ctx, highlight.ID)
	require.NoError(t, err)
	assert.Equal(t, "yellow", gotHighlight.Color)

	// outputs
	output, err := q.CreateOutput(ctx, db.CreateOutputParams{
		NotebookID: notebook.ID, CreatedBy: alice.ID, Kind: "summary",
		Title: "Cells summary", Language: "en",
		Payload:   []byte(`{"markdown":"# Cells"}`),
		SourceIds: []pgtype.UUID{source.ID},
		Model:     text("test-model"), Version: 1, Status: "ready",
	})
	require.NoError(t, err)
	gotOutput, err := q.GetOutput(ctx, output.ID)
	require.NoError(t, err)
	assert.Equal(t, output.ID, gotOutput.ID)
	assert.Equal(t, "summary", gotOutput.Kind)
	assert.Equal(t, []pgtype.UUID{source.ID}, gotOutput.SourceIds)

	// events via the events.Log helper (the real code path)
	err = events.Log(ctx, q, alice.ID, notebook.ID, "note_created",
		json.RawMessage(fmt.Sprintf(`{"note_id":%q}`, note.ID.String())))
	require.NoError(t, err)
	err = events.Log(ctx, q, alice.ID, pgtype.UUID{}, "chat_message_sent", nil)
	require.NoError(t, err)

	eventsForAlice, err := q.ListEventsByUser(ctx, db.ListEventsByUserParams{
		UserID: alice.ID, Limit: 10,
	})
	require.NoError(t, err)
	assert.Len(t, eventsForAlice, 2)
	var types []string
	for _, e := range eventsForAlice {
		types = append(types, e.Type)
	}
	assert.Contains(t, types, "note_created")
	assert.Contains(t, types, "chat_message_sent")

	// recovery_codes (0014): insert, count unused, list metadata, burn
	// atomically once (a second burn matches no unused row).
	recoveryRow, err := q.InsertRecoveryCode(ctx, db.InsertRecoveryCodeParams{
		UserID: alice.ID, CodeHash: "recovery-code-hash-1",
	})
	require.NoError(t, err)
	assert.Equal(t, alice.ID, recoveryRow.UserID)
	assert.False(t, recoveryRow.UsedAt.Valid)
	remaining, err := q.CountUnusedRecoveryCodesByUser(ctx, alice.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), remaining)
	codeMeta, err := q.ListRecoveryCodesByUser(ctx, alice.ID)
	require.NoError(t, err)
	require.Len(t, codeMeta, 1)
	assert.True(t, codeMeta[0].CreatedAt.Valid)
	assert.False(t, codeMeta[0].UsedAt.Valid)
	burnedID, err := q.BurnRecoveryCode(ctx, db.BurnRecoveryCodeParams{
		UserID: alice.ID, CodeHash: "recovery-code-hash-1",
	})
	require.NoError(t, err)
	assert.Equal(t, recoveryRow.ID, burnedID)
	_, err = q.BurnRecoveryCode(ctx, db.BurnRecoveryCodeParams{
		UserID: alice.ID, CodeHash: "recovery-code-hash-1",
	})
	assert.ErrorIs(t, err, pgx.ErrNoRows)
	remaining, err = q.CountUnusedRecoveryCodesByUser(ctx, alice.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(0), remaining)

	// Cascade: deleting a chunk removes only its child embeddings;
	// deleting the source removes every chunk and child.
	currentChunks, err := q.ListChunksBySource(ctx, source.ID)
	require.NoError(t, err)
	require.Len(t, currentChunks, 2)
	require.NoError(t, q.DeleteChunk(ctx, currentChunks[0].ID))
	orphanChildren, err := q.ListChunkEmbeddingsByChunk(ctx, currentChunks[0].ID)
	require.NoError(t, err)
	assert.Empty(t, orphanChildren, "child embeddings must cascade with their chunk")
	remainingChildren, err := q.ListChunkEmbeddingsBySource(ctx, source.ID)
	require.NoError(t, err)
	assert.Len(t, remainingChildren, 1)

	require.NoError(t, q.DeleteSource(ctx, source.ID))
	chunksAfterDelete, err := q.ListChunksBySource(ctx, source.ID)
	require.NoError(t, err)
	assert.Empty(t, chunksAfterDelete)
	childrenAfterDelete, err := q.ListChunkEmbeddingsBySource(ctx, source.ID)
	require.NoError(t, err)
	assert.Empty(t, childrenAfterDelete, "child embeddings must cascade with their source")
}
