// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Phase 12 (data lifecycle + pagination): list pagination on the
// Phase 12 endpoints, account export (own data only, no secrets),
// and account deletion (password-confirmed, cascades, other users
// survive). Same harness as the other phase integration tests.

const (
	phase12AlicePassword = "not-a-real-alice-password-test-fixture"
	phase12BobPassword   = "not-a-real-bob-password-test-fixture"
)

// phase12ModelProvider is a stub provider whose model catalogue is
// fixed, for ListConnectionModels pagination.
type phase12ModelProvider struct {
	models []providers.Model
}

var _ providers.Provider = (*phase12ModelProvider)(nil)

func (p *phase12ModelProvider) Kind() providers.ProviderKind { return providers.KindOpenAIChat }
func (p *phase12ModelProvider) Capabilities() providers.Capabilities {
	return providers.Capabilities{Streaming: true}
}
func (p *phase12ModelProvider) Chat(context.Context, providers.ChatRequest) (<-chan providers.StreamEvent, error) {
	return nil, fmt.Errorf("not used")
}
func (p *phase12ModelProvider) Complete(context.Context, providers.ChatRequest) (*providers.Completion, error) {
	return nil, fmt.Errorf("not used")
}
func (p *phase12ModelProvider) ListModels(context.Context) ([]providers.Model, error) {
	return append([]providers.Model(nil), p.models...), nil
}

// doPhase12 is client.do plus response headers (export download
// headers, the cleared session cookie on deletion).
func (c *client) doPhase12(method, path, body string) (int, http.Header, []byte) {
	c.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pagr-CSRF", "1")
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "pagr_session", Value: c.cookie})
	}
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "pagr_session" {
			c.cookie = cookie.Value
			assert.True(c.t, cookie.HttpOnly, "session cookie must be HttpOnly")
		}
	}
	return rec.Code, rec.Header(), rec.Body.Bytes()
}

type phase12Fixture struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	q       *db.Queries
	blobs   blobstore.BlobStore
	blobDir string

	alice *client
	bob   *client
	anon  *client

	aliceID   pgtype.UUID
	bobID     pgtype.UUID
	aliceMail string
	bobMail   string
}

func phase12UUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id := pgtype.UUID{Valid: true}
	require.NoError(t, id.Scan(s))
	return id
}

func setupPhase12(t *testing.T) *phase12Fixture {
	t.Helper()
	dsn := testDSN(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond)
	_, err = sqlDB.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	require.NoError(t, err)
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool, err := db.NewPool(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	blobDir := t.TempDir()
	blobs, err := blobstore.NewLocal(blobDir)
	require.NoError(t, err)

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 11)
	}
	models := []providers.Model{}
	for i := 1; i <= 5; i++ {
		models = append(models, providers.Model{ID: fmt.Sprintf("model-%d", i)})
	}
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
		SSRFGuard:  &providers.SSRFGuard{AllowPrivate: true, AllowHTTPToLoopback: true},
		Blobs:      blobs,
		ProviderFactory: func(providers.Config) (providers.Provider, error) {
			return &phase12ModelProvider{models: models}, nil
		},
	})

	f := &phase12Fixture{
		t:       t,
		ctx:     ctx,
		pool:    pool,
		q:       db.New(pool),
		blobs:   blobs,
		blobDir: blobDir,
		alice:   &client{t: t, router: router},
		bob:     &client{t: t, router: router},
		anon:    &client{t: t, router: router},
	}
	f.aliceMail = "alice12@example.com"
	f.bobMail = "bob12@example.com"
	f.aliceID = phase12UUID(t, f.signup(f.alice, f.aliceMail, phase12AlicePassword))
	f.bobID = phase12UUID(t, f.signup(f.bob, f.bobMail, phase12BobPassword))
	return f
}

func (f *phase12Fixture) signup(c *client, email, password string) string {
	c.t.Helper()
	code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
		fmt.Sprintf(`{"email":%q,"password":%q}`, email, password))
	require.Equal(c.t, http.StatusCreated, code, string(body))
	var u struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(c.t, json.Unmarshal(body, &u))
	return u.User.ID
}

func (f *phase12Fixture) createNotebook(c *client, title string) (string, pgtype.UUID) {
	c.t.Helper()
	code, body := c.do(http.MethodPost, "/api/v1/notebooks", fmt.Sprintf(`{"title":%q}`, title))
	require.Equal(c.t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(c.t, json.Unmarshal(body, &nb))
	return nb.ID, phase12UUID(c.t, nb.ID)
}

func (f *phase12Fixture) addAccess(nb, user pgtype.UUID, role string, addedBy pgtype.UUID) {
	f.t.Helper()
	_, err := f.q.CreateNotebookAccess(f.ctx, db.CreateNotebookAccessParams{
		NotebookID: nb, UserID: user, Role: role, AddedBy: addedBy,
	})
	require.NoError(f.t, err)
}

func (f *phase12Fixture) seedSource(nb pgtype.UUID, title string, createdBy pgtype.UUID, blobKey, extractedKey string) db.Source {
	f.t.Helper()
	src, err := f.q.CreateSource(f.ctx, db.CreateSourceParams{
		NotebookID: nb, Type: "text", Title: title, Status: "ready",
		KeyTopics: []byte(`[]`), CreatedBy: createdBy,
		BlobKey: pgtype.Text{String: blobKey, Valid: blobKey != ""},
	})
	require.NoError(f.t, err)
	if extractedKey != "" {
		_, err := f.pool.Exec(f.ctx, "UPDATE sources SET extracted_blob_key = $2 WHERE id = $1", src.ID, extractedKey)
		require.NoError(f.t, err)
		src.ExtractedBlobKey = pgtype.Text{String: extractedKey, Valid: true}
	}
	return src
}

func (f *phase12Fixture) seedNote(nb, author pgtype.UUID, title, plain string) db.Note {
	f.t.Helper()
	content := fmt.Sprintf(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":%q}]}]}`, plain)
	row, err := f.q.CreateNote(f.ctx, db.CreateNoteParams{
		NotebookID: nb, AuthorID: author, Title: title,
		Content: []byte(content), PlainText: plain,
	})
	require.NoError(f.t, err)
	return row
}

func (f *phase12Fixture) seedChat(nb, user pgtype.UUID, title string) db.Chat {
	f.t.Helper()
	row, err := f.q.CreateChat(f.ctx, db.CreateChatParams{NotebookID: nb, UserID: user, Title: title})
	require.NoError(f.t, err)
	return row
}

func (f *phase12Fixture) seedMessage(chatID pgtype.UUID, role, content string) db.Message {
	f.t.Helper()
	row, err := f.q.CreateMessage(f.ctx, db.CreateMessageParams{
		ChatID: chatID, Role: role, Content: content, Citations: []byte(`[]`),
	})
	require.NoError(f.t, err)
	return row
}

func (f *phase12Fixture) seedOutput(nb, creator pgtype.UUID, title, bodyMarker string) db.Output {
	f.t.Helper()
	payload := fmt.Sprintf(`{"body":%q,"citations":[]}`, bodyMarker)
	row, err := f.q.CreateOutput(f.ctx, db.CreateOutputParams{
		NotebookID: nb, CreatedBy: creator, Kind: "summary", Title: title,
		Language: "en", Payload: []byte(payload), SourceIds: []pgtype.UUID{},
		Version: 1, Status: "ready",
	})
	require.NoError(f.t, err)
	return row
}

func (f *phase12Fixture) seedHighlight(sourceID, user pgtype.UUID, color, quote string) db.Highlight {
	f.t.Helper()
	anchor := fmt.Sprintf(`{"quote":%q,"page":1,"start":0,"end":3}`, quote)
	row, err := f.q.CreateHighlight(f.ctx, db.CreateHighlightParams{
		SourceID: sourceID, UserID: user, Color: color, Anchor: []byte(anchor),
	})
	require.NoError(f.t, err)
	return row
}

func (f *phase12Fixture) createConnection(c *client, apiKey, model string) string {
	c.t.Helper()
	code, body := c.do(http.MethodPost, "/api/v1/connections",
		fmt.Sprintf(`{"kind":"api_key","api_key":%q,"default_model":%q}`, apiKey, model))
	require.Equal(c.t, http.StatusCreated, code, string(body))
	assert.NotContains(c.t, string(body), apiKey, "connection create must not echo the key")
	var conn struct {
		ID string `json:"id"`
	}
	require.NoError(c.t, json.Unmarshal(body, &conn))
	return conn.ID
}

func (f *phase12Fixture) setTime(table, column, id string, minutes int) {
	_, err := f.pool.Exec(f.ctx, fmt.Sprintf(
		"UPDATE %s SET %s = timestamptz '2026-01-01 00:00:00+00' + make_interval(mins => $2) WHERE id = $1",
		table, column), id, minutes)
	require.NoError(f.t, err)
}

func (f *phase12Fixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	require.NoError(f.t, f.pool.QueryRow(f.ctx, query, args...).Scan(&n))
	return n
}

func (f *phase12Fixture) putBlob(key string) {
	f.t.Helper()
	_, err := f.blobs.Put(f.ctx, key, strings.NewReader("blob-bytes-"+key))
	require.NoError(f.t, err)
}

func (f *phase12Fixture) blobExists(key string) bool {
	_, err := os.Stat(filepath.Join(f.blobDir, filepath.FromSlash(key)))
	return err == nil
}

func (f *phase12Fixture) getIDs(c *client, path string) (ids []string, raw string) {
	c.t.Helper()
	code, body := c.do(http.MethodGet, path, "")
	require.Equal(c.t, http.StatusOK, code, string(body))
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	require.NoError(c.t, json.Unmarshal(body, &list))
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	return ids, string(body)
}

func TestIntegrationPhase12Pagination(t *testing.T) {
	f := setupPhase12(t)

	nb1ID, nb1 := f.createNotebook(f.alice, "Page notebook one")
	nb2ID, _ := f.createNotebook(f.alice, "Page notebook two")
	f.setTime("notebooks", "created_at", nb1ID, 1)
	f.setTime("notebooks", "created_at", nb2ID, 2)

	src1 := f.seedSource(nb1, "Source one", f.aliceID, "", "")
	src2 := f.seedSource(nb1, "Source two", f.aliceID, "", "")
	src3 := f.seedSource(nb1, "Source three", f.aliceID, "", "")
	f.setTime("sources", "created_at", src1.ID.String(), 1)
	f.setTime("sources", "created_at", src2.ID.String(), 2)
	f.setTime("sources", "created_at", src3.ID.String(), 3)

	note1 := f.seedNote(nb1, f.aliceID, "Note one", "note one")
	note2 := f.seedNote(nb1, f.aliceID, "Note two", "note two")
	note3 := f.seedNote(nb1, f.aliceID, "Note three", "note three")
	f.setTime("notes", "updated_at", note1.ID.String(), 1)
	f.setTime("notes", "updated_at", note2.ID.String(), 2)
	f.setTime("notes", "updated_at", note3.ID.String(), 3)

	chat1 := f.seedChat(nb1, f.aliceID, "Chat one")
	chat2 := f.seedChat(nb1, f.aliceID, "Chat two")
	f.setTime("chats", "created_at", chat1.ID.String(), 1)
	f.setTime("chats", "created_at", chat2.ID.String(), 2)
	msg1 := f.seedMessage(chat1.ID, "user", "message one")
	msg2 := f.seedMessage(chat1.ID, "assistant", "message two")
	msg3 := f.seedMessage(chat1.ID, "user", "message three")
	f.setTime("messages", "created_at", msg1.ID.String(), 1)
	f.setTime("messages", "created_at", msg2.ID.String(), 2)
	f.setTime("messages", "created_at", msg3.ID.String(), 3)

	out1 := f.seedOutput(nb1, f.aliceID, "Output one", "output one body")
	out2 := f.seedOutput(nb1, f.aliceID, "Output two", "output two body")
	f.setTime("outputs", "created_at", out1.ID.String(), 1)
	f.setTime("outputs", "created_at", out2.ID.String(), 2)

	hl1 := f.seedHighlight(src1.ID, f.aliceID, "crimson", "first")
	hl2 := f.seedHighlight(src1.ID, f.aliceID, "amber", "second")
	f.setTime("highlights", "created_at", hl1.ID.String(), 1)
	f.setTime("highlights", "created_at", hl2.ID.String(), 2)

	conn1 := f.createConnection(f.alice, "sk-page-conn-one-1111", "model-1")
	conn2 := f.createConnection(f.alice, "sk-page-conn-two-2222", "model-2")
	f.setTime("provider_connections", "created_at", conn1, 1)
	f.setTime("provider_connections", "created_at", conn2, 2)

	// Notebooks: newest first, exact pages, beyond end, limit 0.
	ids, _ := f.getIDs(f.alice, "/api/v1/notebooks?limit=1")
	assert.Equal(t, []string{nb2ID}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks?limit=1&offset=1")
	assert.Equal(t, []string{nb1ID}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks?limit=0")
	assert.ElementsMatch(t, []string{nb1ID, nb2ID}, ids, "limit=0 clamps to the default page")
	_, raw := f.getIDs(f.alice, "/api/v1/notebooks?offset=99")
	assert.Contains(t, raw, `"items":[]`)

	// Sources: ascending creation order preserved across pages.
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/sources?limit=2")
	assert.Equal(t, []string{src1.ID.String(), src2.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/sources?limit=2&offset=2")
	assert.Equal(t, []string{src3.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/sources")
	assert.Len(t, ids, 3, "no params keeps previous behaviour (default page)")

	// Notes (updated_at DESC), chats, messages.
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/notes?limit=2")
	assert.Equal(t, []string{note3.ID.String(), note2.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/notes?limit=2&offset=2")
	assert.Equal(t, []string{note1.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/chats?limit=1&offset=1")
	assert.Equal(t, []string{chat2.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/chats/"+chat1.ID.String()+"/messages?limit=2&offset=2")
	assert.Equal(t, []string{msg3.ID.String()}, ids)

	// Outputs: newest first.
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/outputs?limit=1")
	assert.Equal(t, []string{out2.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/outputs?limit=1&offset=1")
	assert.Equal(t, []string{out1.ID.String()}, ids)

	// Highlights: per source and per notebook.
	ids, _ = f.getIDs(f.alice, "/api/v1/sources/"+src1.ID.String()+"/highlights?limit=1&offset=1")
	assert.Equal(t, []string{hl2.ID.String()}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/notebooks/"+nb1ID+"/highlights?limit=1")
	assert.Equal(t, []string{hl2.ID.String()}, ids, "notebook highlights are newest first")

	// Connections and their upstream model catalogue.
	ids, _ = f.getIDs(f.alice, "/api/v1/connections?limit=1&offset=1")
	assert.Equal(t, []string{conn2}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/connections/"+conn1+"/models?limit=2")
	assert.Equal(t, []string{"model-1", "model-2"}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/connections/"+conn1+"/models?limit=2&offset=4")
	assert.Equal(t, []string{"model-5"}, ids)
	ids, _ = f.getIDs(f.alice, "/api/v1/connections/"+conn1+"/models?limit=9999")
	assert.Len(t, ids, 5, "oversized limit clamps to max but returns the whole catalogue here")
	_, raw = f.getIDs(f.alice, "/api/v1/connections/"+conn1+"/models?offset=99")
	assert.Contains(t, raw, `"items":[]`)
}

func TestIntegrationPhase12ExportMe(t *testing.T) {
	f := setupPhase12(t)

	// Unauthenticated export is rejected.
	code, _ := f.anon.do(http.MethodGet, "/api/v1/me/export", "")
	assert.Equal(t, http.StatusUnauthorized, code)

	aliceNBID, aliceNB := f.createNotebook(f.alice, "Alice owned notebook marker")
	_, bobNB := f.createNotebook(f.bob, "Bob owned notebook marker")
	f.addAccess(aliceNB, f.bobID, "member", f.aliceID)
	f.addAccess(bobNB, f.aliceID, "member", f.bobID)

	src := f.seedSource(aliceNB, "Alice source marker", f.aliceID, "", "")
	f.seedNote(aliceNB, f.aliceID, "Alice note marker", "alice note marker body")
	f.seedNote(aliceNB, f.bobID, "Bob note marker", "bob note marker body")
	f.seedHighlight(src.ID, f.aliceID, "crimson", "alice highlight marker")
	f.seedHighlight(src.ID, f.bobID, "amber", "bob highlight marker")
	f.seedOutput(aliceNB, f.aliceID, "Alice output marker", "alice output marker body")
	f.seedOutput(aliceNB, f.bobID, "Bob output marker", "bob output marker body")
	aliceChat := f.seedChat(aliceNB, f.aliceID, "Alice chat marker")
	f.seedMessage(aliceChat.ID, "user", "alice message marker")
	bobChat := f.seedChat(aliceNB, f.bobID, "Bob chat marker")
	f.seedMessage(bobChat.ID, "user", "bob message marker")
	f.seedSource(bobNB, "Bob own source marker", f.bobID, "", "")

	secretKey := "sk-alice-secret-marker-9999"
	f.createConnection(f.alice, secretKey, "model-1")

	code, header, body := f.alice.doPhase12(http.MethodGet, "/api/v1/me/export", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, header.Get("Content-Disposition"), "attachment")
	assert.Contains(t, header.Get("Content-Disposition"), "pagr-export.json")
	assert.Equal(t, "application/json", header.Get("Content-Type"))

	raw := string(body)
	assert.Contains(t, raw, "Alice owned notebook marker")
	assert.Contains(t, raw, "Alice source marker")
	assert.Contains(t, raw, "Alice note marker")
	assert.Contains(t, raw, "alice highlight marker")
	assert.Contains(t, raw, "Alice output marker")
	assert.Contains(t, raw, "Alice chat marker")
	assert.Contains(t, raw, "alice message marker")
	// Other users' data must not leak: bob's personal/authored items
	// in alice's notebook, and bob's own notebook entirely.
	for _, marker := range []string{
		"Bob note marker", "bob note marker body",
		"bob highlight marker",
		"Bob output marker", "bob output marker body",
		"Bob chat marker", "bob message marker",
		"Bob owned notebook marker", "Bob own source marker",
	} {
		assert.NotContains(t, raw, marker)
	}
	// Secrets must not leak: the plaintext key that was encrypted at
	// rest, the stored password hash, the password itself, the
	// session token, and any credential fields.
	aliceRow, err := f.q.GetUser(f.ctx, f.aliceID)
	require.NoError(t, err)
	for _, secret := range []string{
		secretKey, aliceRow.PasswordHash, phase12AlicePassword,
		f.alice.cookie, "password_hash", "credential_enc", "token_hash",
	} {
		assert.NotContains(t, raw, secret)
	}
	assert.NotContains(t, raw, f.bobMail)

	// Structure: profile plus owned notebooks, each carrying its
	// collections (caller's filtered items only).
	var export struct {
		ExportedAt string `json:"exported_at"`
		User       struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
		Notebooks []map[string]any `json:"notebooks"`
	}
	require.NoError(t, json.Unmarshal(body, &export))
	assert.NotEmpty(t, export.ExportedAt)
	assert.Equal(t, f.aliceID.String(), export.User.ID)
	assert.Equal(t, f.aliceMail, export.User.Email)
	require.Len(t, export.Notebooks, 1, "only the caller's owned notebook is exported")
	nb := export.Notebooks[0]
	assert.Equal(t, aliceNBID, nb["id"])
	for key, want := range map[string]int{
		"sources": 1, "notes": 1, "highlights": 1, "outputs": 1, "chats": 1, "captures": 0,
	} {
		items, ok := nb[key].([]any)
		require.True(t, ok, "%s must be an array", key)
		assert.Len(t, items, want, "%s", key)
	}
	chats := nb["chats"].([]any)
	chat0 := chats[0].(map[string]any)
	messages, ok := chat0["messages"].([]any)
	require.True(t, ok, "chat must carry messages")
	require.Len(t, messages, 1)
	assert.Equal(t, "alice message marker", messages[0].(map[string]any)["content"])

	// Bob's export is the mirror image: his owned notebook only, and
	// none of alice's owned-notebook content.
	code, body = f.bob.do(http.MethodGet, "/api/v1/me/export", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Bob owned notebook marker")
	assert.NotContains(t, string(body), "Alice owned notebook marker")
	assert.NotContains(t, string(body), "alice message marker")
}

func TestIntegrationPhase12DeleteMe(t *testing.T) {
	f := setupPhase12(t)

	aliceNBID, aliceNB := f.createNotebook(f.alice, "Alice notebook to delete")
	bobNBID, bobNB := f.createNotebook(f.bob, "Bob notebook survivor")
	f.addAccess(aliceNB, f.bobID, "member", f.aliceID)
	f.addAccess(bobNB, f.aliceID, "member", f.bobID)

	aliceOriginalKey := "phase12/alice-original"
	aliceExtractedKey := "phase12/alice-extracted"
	bobInAliceKey := "phase12/bob-in-alice"
	bobOwnKey := "phase12/bob-own"
	for _, key := range []string{aliceOriginalKey, aliceExtractedKey, bobInAliceKey, bobOwnKey} {
		f.putBlob(key)
	}
	aliceSrc := f.seedSource(aliceNB, "Alice source", f.aliceID, aliceOriginalKey, aliceExtractedKey)
	f.seedSource(aliceNB, "Bob source in alice notebook", f.bobID, bobInAliceKey, "")
	bobSrc := f.seedSource(bobNB, "Bob source survivor", f.bobID, bobOwnKey, "")

	// Alice's personal rows inside bob's notebook (must go with her
	// account) and bob's own rows there (must survive).
	aliceChatInBob := f.seedChat(bobNB, f.aliceID, "Alice chat in bob notebook")
	aliceMsg := f.seedMessage(aliceChatInBob.ID, "user", "alice message in bob notebook")
	aliceNoteInBob := f.seedNote(bobNB, f.aliceID, "Alice note in bob notebook", "alice note body")
	aliceHLInBob := f.seedHighlight(bobSrc.ID, f.aliceID, "crimson", "alice highlight in bob")
	aliceOutInBob := f.seedOutput(bobNB, f.aliceID, "Alice output in bob notebook", "alice output body")
	bobChatInBob := f.seedChat(bobNB, f.bobID, "Bob chat survivor")
	bobMsg := f.seedMessage(bobChatInBob.ID, "user", "bob message survivor")
	bobNote := f.seedNote(bobNB, f.bobID, "Bob note survivor", "bob note body")
	bobHL := f.seedHighlight(bobSrc.ID, f.bobID, "amber", "bob highlight survivor")
	bobOut := f.seedOutput(bobNB, f.bobID, "Bob output survivor", "bob output body")
	f.createConnection(f.alice, "sk-alice-delete-marker-7777", "model-1")

	// Unauthenticated deletion is rejected (CSRF header present,
	// session absent -> 401 from requireUser).
	code, _ := f.anon.do(http.MethodDelete, "/api/v1/me",
		fmt.Sprintf(`{"password":%q}`, phase12AlicePassword))
	assert.Equal(t, http.StatusUnauthorized, code)

	// Authenticated but missing the CSRF header: middleware 403,
	// nothing deleted.
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/me",
		strings.NewReader(fmt.Sprintf(`{"password":%q}`, phase12AlicePassword)))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "pagr_session", Value: f.alice.cookie})
	rec := httptest.NewRecorder()
	f.alice.router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Wrong (and empty) password: rejected, nothing deleted.
	for _, pw := range []string{"wrong password 999", ""} {
		code, body := f.alice.do(http.MethodDelete, "/api/v1/me",
			fmt.Sprintf(`{"password":%q}`, pw))
		assert.Equal(t, http.StatusUnauthorized, code, "password %q: %s", pw, body)
	}
	code, body := f.alice.do(http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusOK, code, string(body), "account must survive wrong-password attempts")
	assert.True(t, f.blobExists(aliceOriginalKey), "blobs must survive wrong-password attempts")
	assert.Equal(t, 1, f.count("SELECT count(*) FROM users WHERE id = $1", f.aliceID))

	// Correct password: 204, session cookie cleared.
	code, header, body := f.alice.doPhase12(http.MethodDelete, "/api/v1/me",
		fmt.Sprintf(`{"password":%q}`, phase12AlicePassword))
	require.Equal(t, http.StatusNoContent, code, string(body))
	cleared := false
	for _, setCookie := range header.Values("Set-Cookie") {
		if strings.HasPrefix(setCookie, "pagr_session=") && strings.Contains(setCookie, "Max-Age=0") {
			cleared = true
		}
	}
	assert.True(t, cleared, "delete must clear the session cookie; got %v", header.Values("Set-Cookie"))
	assert.Empty(t, f.alice.cookie, "client cookie jar should be cleared")

	// The user and everything cascaded from her are gone.
	_, err := f.q.GetUser(f.ctx, f.aliceID)
	assert.True(t, errors.Is(err, pgx.ErrNoRows), "user row must be deleted, got %v", err)
	for _, tc := range []struct{ name, query string }{
		{"sessions", "SELECT count(*) FROM sessions WHERE user_id = $1"},
		{"connections", "SELECT count(*) FROM provider_connections WHERE user_id = $1"},
		{"oauth states", "SELECT count(*) FROM provider_oauth_states WHERE user_id = $1"},
		{"owned notebooks", "SELECT count(*) FROM notebooks WHERE owner_id = $1"},
		{"chats", "SELECT count(*) FROM chats WHERE user_id = $1"},
		{"notes authored", "SELECT count(*) FROM notes WHERE author_id = $1"},
		{"highlights", "SELECT count(*) FROM highlights WHERE user_id = $1"},
		{"outputs created", "SELECT count(*) FROM outputs WHERE created_by = $1"},
		{"events", "SELECT count(*) FROM events WHERE user_id = $1"},
		{"memberships", "SELECT count(*) FROM notebook_access WHERE user_id = $1"},
	} {
		assert.Equal(t, 0, f.count(tc.query, f.aliceID), tc.name)
	}
	// Her source (with chunks cascading from the owned notebook) is gone.
	assert.Equal(t, 0, f.count("SELECT count(*) FROM sources WHERE id = $1", aliceSrc.ID))
	assert.Equal(t, 0, f.count("SELECT count(*) FROM chats WHERE id = $1", aliceChatInBob.ID))
	assert.Equal(t, 0, f.count("SELECT count(*) FROM messages WHERE id = $1", aliceMsg.ID))
	assert.Equal(t, 0, f.count("SELECT count(*) FROM notes WHERE id = $1", aliceNoteInBob.ID))
	assert.Equal(t, 0, f.count("SELECT count(*) FROM highlights WHERE id = $1", aliceHLInBob.ID))
	assert.Equal(t, 0, f.count("SELECT count(*) FROM outputs WHERE id = $1", aliceOutInBob.ID))
	assert.Equal(t, 0, f.count("SELECT count(*) FROM notebooks WHERE id = $1", phase12UUID(t, aliceNBID)))

	// Blobs for sources in the owned notebook are removed; bob's
	// blob in his surviving notebook is untouched.
	assert.False(t, f.blobExists(aliceOriginalKey))
	assert.False(t, f.blobExists(aliceExtractedKey))
	assert.False(t, f.blobExists(bobInAliceKey), "bob's source in the deleted owned notebook cascades with it")
	assert.True(t, f.blobExists(bobOwnKey))

	// Bob and his notebook survive intact, minus alice's membership.
	code, body = f.bob.do(http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusOK, code, string(body))
	code, body = f.bob.do(http.MethodGet, "/api/v1/notebooks/"+bobNBID, "")
	assert.Equal(t, http.StatusOK, code, string(body))
	code, body = f.bob.do(http.MethodGet, "/api/v1/notebooks/"+bobNBID+"/sources", "")
	assert.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Bob source survivor")
	code, body = f.bob.do(http.MethodGet, "/api/v1/notebooks", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Bob notebook survivor")
	assert.NotContains(t, string(body), "Alice notebook to delete")
	assert.Equal(t, 1, f.count("SELECT count(*) FROM chats WHERE id = $1", bobChatInBob.ID))
	assert.Equal(t, 1, f.count("SELECT count(*) FROM messages WHERE id = $1", bobMsg.ID))
	assert.Equal(t, 1, f.count("SELECT count(*) FROM notes WHERE id = $1", bobNote.ID))
	assert.Equal(t, 1, f.count("SELECT count(*) FROM highlights WHERE id = $1", bobHL.ID))
	assert.Equal(t, 1, f.count("SELECT count(*) FROM outputs WHERE id = $1", bobOut.ID))
	assert.Equal(t, 1, f.count("SELECT count(*) FROM notebook_access WHERE notebook_id = $1 AND user_id = $2", bobNB, f.bobID))

	// Alice can no longer sign in, and a second delete is unauthenticated.
	code, _ = f.anon.do(http.MethodPost, "/api/v1/auth/login",
		fmt.Sprintf(`{"email":%q,"password":%q}`, f.aliceMail, phase12AlicePassword))
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = f.alice.do(http.MethodDelete, "/api/v1/me",
		fmt.Sprintf(`{"password":%q}`, phase12AlicePassword))
	assert.Equal(t, http.StatusUnauthorized, code)
}
