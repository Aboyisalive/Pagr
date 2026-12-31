// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// Phase 8: notes in a zero-source notebook, save-from-chat with
// citation footnote links, note_created/note_edited events, and
// permission edges (foreign message 404, user message 400).
func TestIntegrationPhase8Notes(t *testing.T) {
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
	masterKey := make([]byte, 32)
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		MasterKey:  masterKey,
	})
	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}
	signup := func(c *client, email string) string {
		code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
			fmt.Sprintf(`{"email":%q,"password":"not-a-real-password-test-fixture"}`, email))
		require.Equal(t, http.StatusCreated, code, string(body))
		var u struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		require.NoError(t, json.Unmarshal(body, &u))
		return u.User.ID
	}
	aliceID := signup(alice, "alice8@example.com")
	signup(bob, "bob8@example.com")
	aliceUUID := pgtype.UUID{Valid: true}
	require.NoError(t, aliceUUID.Scan(aliceID))

	code, body := alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Zero sources"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	notebookID := pgtype.UUID{Valid: true}
	require.NoError(t, notebookID.Scan(nb.ID))

	// Create + edit + reload persistence, zero sources.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/notes", `{}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var note struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &note))
	code, body = alice.do(http.MethodPatch, "/api/v1/notes/"+note.ID,
		`{"title":"Revision","plain_text":"ATP notes","content":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"ATP notes"}]}]}}`)
	require.Equal(t, http.StatusOK, code, string(body))
	code, body = alice.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/notes", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "ATP notes")

	// Seed a chat with a cited assistant answer (mock-provider shape).
	chat, err := q.CreateChat(ctx, db.CreateChatParams{
		NotebookID: notebookID, UserID: aliceUUID, Title: "Chat",
	})
	require.NoError(t, err)
	userMsg, err := q.CreateMessage(ctx, db.CreateMessageParams{
		ChatID: chat.ID, Role: "user", Content: "How do cells make energy?",
		Citations: []byte(`{"items":[]}`),
	})
	require.NoError(t, err)
	citations := `{"items":[{"n":1,"chunk_id":"00000000-0000-4000-8000-0000000000cc","source_id":"00000000-0000-4000-8000-0000000000bb","source_title":"Cells paper","page":4,"quote":"Mitochondria produce ATP.","char_start":0,"char_end":25}],"web_items":[{"n":1,"title":"Mitochondrion","url":"https://en.wikipedia.org/wiki/Mitochondrion"}],"answer_basis":"sources_web_checked"}`
	answer, err := q.CreateMessage(ctx, db.CreateMessageParams{
		ChatID: chat.ID, Role: "assistant",
		Content:   "Cells make **ATP** [1], confirmed [W1].",
		Citations: []byte(citations),
	})
	require.NoError(t, err)

	// Save-from-chat: formatted doc, footnote links, from_message_id.
	code, body = alice.do(http.MethodPost,
		"/api/v1/messages/"+answer.ID.String()+"/save-as-note",
		`{"title":"Saved answer"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var saved struct {
		ID            string  `json:"id"`
		Title         string  `json:"title"`
		PlainText     string  `json:"plain_text"`
		FromMessageID *string `json:"from_message_id"`
		Content       struct {
			Type string `json:"type"`
		} `json:"content"`
	}
	require.NoError(t, json.Unmarshal(body, &saved))
	assert.Equal(t, "Saved answer", saved.Title)
	require.NotNil(t, saved.FromMessageID)
	assert.Equal(t, answer.ID.String(), *saved.FromMessageID)
	assert.Equal(t, "doc", saved.Content.Type)
	assert.Contains(t, string(body), `"type":"bold"`)
	assert.Contains(t, string(body), "tab=sources")
	assert.Contains(t, string(body), "https://en.wikipedia.org/wiki/Mitochondrion")
	assert.Contains(t, saved.PlainText, "Citations")
	assert.Contains(t, saved.PlainText, "[1] Cells paper")

	// Edges: user message 400, foreign user 404, missing 404.
	code, _ = alice.do(http.MethodPost,
		"/api/v1/messages/"+userMsg.ID.String()+"/save-as-note", `{}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = bob.do(http.MethodPost,
		"/api/v1/messages/"+answer.ID.String()+"/save-as-note", `{}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = alice.do(http.MethodPost,
		"/api/v1/messages/00000000-0000-4000-8000-000000000001/save-as-note", `{}`)
	assert.Equal(t, http.StatusNotFound, code)

	// Events: note_created (manual + saved) and note_edited logged.
	events, err := q.ListEventsByNotebook(ctx, db.ListEventsByNotebookParams{
		NotebookID: notebookID, Limit: 50,
	})
	require.NoError(t, err)
	types := map[string]int{}
	for _, e := range events {
		types[e.Type]++
	}
	assert.GreaterOrEqual(t, types["note_created"], 2, "events: %v", types)
	assert.GreaterOrEqual(t, types["note_edited"], 1, "events: %v", types)

	// Delete still works.
	code, _ = alice.do(http.MethodDelete, "/api/v1/notes/"+saved.ID, "")
	assert.Equal(t, http.StatusNoContent, code)
}
