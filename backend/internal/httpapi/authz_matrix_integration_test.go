// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Phase 12 (chunk B) security tests: an authorization matrix over
// every resource family, plus a secrets-in-logs/errors pass.
//
// Roles seeded on one owner notebook, mirroring the access model in
// internal/access: owner (all actions), member (all but
// manage_access), recipient (view/use only), a foreign authenticated
// user with no access row, and unauthenticated. Conventions asserted
// here are the existing ones, not new policy: no access row (or a
// per-user resource owned by someone else) is 404, a role that lacks
// the action is 403, and unauthenticated is 401 (see
// authorizeNotebook, loadOwnChat, loadOwnHighlight, and the
// connection service's ownership 404s).
//
// Structure: a table-driven matrix covers the non-destructive routes
// (same path/body for every role). Destructive routes (DELETEs) and
// per-user resources (own chats, own highlights, own connections)
// get dedicated blocks with disposable resources, denied actors
// first and the allowed owner last, so an allowed delete never
// destroys a resource a later assertion still needs.
//
// Routes with no dedicated test here, and where they are covered:
//   - Authenticated OAuth start/callback success flows: covered by
//     connections_integration_test.go and oauth_test.go; here only
//     the unauthenticated 401 rows are asserted.
//   - Single-resource GET for connections, outputs and notes: no
//     such routes exist in the OpenAPI spec; the list endpoints are
//     the read paths and are asserted (including what each role's
//     list must NOT contain).
//   - Notebook access/sharing CRUD endpoints: none exist. Access
//     rows are seeded directly (as in the other integration tests);
//     the owner-only access_mode PATCH is covered by the notebook
//     PATCH row.
//   - DELETE /me success cascade: covered by
//     TestIntegrationPhase12DeleteMe (chunk A); here the anon and
//     wrong-password rows only.
//   - Generation/chat worker internals (queued -> ready, citation
//     parsing, web cross-reference): covered by the Phase 10 and
//     cited-chat integration tests; here generation/chat are
//     exercised only for their authorization outcome, behind the
//     existing fake provider/enqueuer/embedder seams.
//   - SSRF on URL ingestion and uploads: covered by the provider
//     and sidecar suites (redirect-to-private, blocked ranges, size
//     caps) and the "not a pdf" upload case in
//     sources_integration_test.go; the upload-sniffing block below
//     adds only the HTML-as-pdf and oversize cases.

const (
	authzOwnerPassword     = "owner-matrix-password-1"
	authzMemberPassword    = "member-matrix-password-1"
	authzRecipientPassword = "recipient-matrix-password-1"
	authzForeignPassword   = "foreign-matrix-password-1"
	// authzMarkerKey is the synthetic provider credential for the
	// secrets pass: distinctive, and free of LIKE wildcards so it can
	// be searched for in the events table.
	authzMarkerKey = "sk-markerSECRET9f8e7d6c"
)

type authzMatrix struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	q      *db.Queries
	blobs  blobstore.BlobStore
	logBuf *bytes.Buffer
	enq    *fakeEnqueuer

	owner, member, recipient, foreign, anon *client

	ownerID, memberID, recipientID, foreignID pgtype.UUID
	ownerMail, memberMail                     string

	nbID     string
	nbUUID   pgtype.UUID
	srcID    string
	chunkID  string
	noteID   string
	hlOwner  string // owner's highlight on the main source (DB-seeded)
	hlRecip  string // recipient's own highlight on the main source
	hlOwnerD string // owner's disposable highlight (delete target)
	chatID   string // owner's main chat
	msgID    string // assistant message in the owner's main chat

	outReady       string
	outFailedOwner string
	outFailedMem   string
	outDelOwner    string
	outDelMember   string

	noteDelOwner  string
	noteDelMember string
	srcPatchID    string
	srcDelOwner   string
	srcDelMember  string

	msgMemberOwn string // assistant message in member's own chat
	msgRecipOwn  string // assistant message in recipient's own chat

	connOwner, connMember, connRecipient, connForeign string
}

func authzUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id := pgtype.UUID{Valid: true}
	require.NoError(t, id.Scan(s))
	return id
}

func (f *authzMatrix) actor(name string) *client {
	switch name {
	case "owner":
		return f.owner
	case "member":
		return f.member
	case "recipient":
		return f.recipient
	case "foreign":
		return f.foreign
	default:
		return f.anon
	}
}

var authzRoles = []string{"owner", "member", "recipient", "foreign", "anon"}

func (f *authzMatrix) expect(c *client, method, path, body string, want int, label string) []byte {
	f.t.Helper()
	code, resp := c.do(method, path, body)
	assert.Equal(f.t, want, code, "%s: %s", label, string(resp))
	return resp
}

func setupAuthzMatrix(t *testing.T) *authzMatrix {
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
	q := db.New(pool)

	blobs, err := blobstore.NewLocal(t.TempDir())
	require.NoError(t, err)

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 21)
	}
	fake := &fakeChatProvider{response: "Mitochondria produce ATP [1]."}
	enq := &fakeEnqueuer{}
	logBuf := &bytes.Buffer{}
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(logBuf, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL:  time.Hour,
		MasterKey:   masterKey,
		SSRFGuard:   &providers.SSRFGuard{AllowPrivate: true, AllowHTTPToLoopback: true},
		Blobs:       blobs,
		Enqueuer:    enq,
		MaxPDFBytes: 1024, // small, so the oversize upload row stays tiny
		Embedder:    basisEmbedder{},
		ProviderFactory: func(providers.Config) (providers.Provider, error) {
			return fake, nil
		},
		// The matrix fires every expensive route once per role; keep
		// the per-client buckets out of the way of authorization.
		RateLimits: httpapi.RateLimitConfig{
			ChatLimit: 10000, GenerationLimit: 10000, RetrieveLimit: 10000, IngestLimit: 10000,
		},
	})

	f := &authzMatrix{
		t: t, ctx: ctx, pool: pool, q: q, blobs: blobs, logBuf: logBuf, enq: enq,
		owner:     &client{t: t, router: router},
		member:    &client{t: t, router: router},
		recipient: &client{t: t, router: router},
		foreign:   &client{t: t, router: router},
		anon:      &client{t: t, router: router},
	}
	f.ownerMail = "owner-authz@example.com"
	f.memberMail = "member-authz@example.com"

	f.ownerID = authzUUID(t, f.signup(f.owner, f.ownerMail, authzOwnerPassword))
	f.memberID = authzUUID(t, f.signup(f.member, f.memberMail, authzMemberPassword))
	f.recipientID = authzUUID(t, f.signup(f.recipient, "recipient-authz@example.com", authzRecipientPassword))
	f.foreignID = authzUUID(t, f.signup(f.foreign, "foreign-authz@example.com", authzForeignPassword))

	// Owner notebook + shared access rows (seeded directly: there
	// are no access-management endpoints).
	code, body := f.owner.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Authz matrix notebook"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	f.nbID = nb.ID
	f.nbUUID = authzUUID(t, nb.ID)
	f.addAccess(f.memberID, "member")
	f.addAccess(f.recipientID, "recipient")

	// Main source: ready PDF with original + extracted blobs, one
	// chunk, and a basis(0) embedding so retrieval/chat ground.
	originalKey := "authzmatrix/main-original"
	extractedKey := "authzmatrix/main-extracted"
	for key, content := range map[string]string{
		originalKey:  "%PDF-1.4 matrix original bytes",
		extractedKey: `{"Title":"Matrix source","PageCount":1,"Pages":[{"page":1,"text":"Mitochondria produce ATP for the cell."}]}`,
	} {
		_, err := blobs.Put(ctx, key, strings.NewReader(content))
		require.NoError(t, err)
	}
	src, err := q.CreateSource(ctx, db.CreateSourceParams{
		NotebookID: f.nbUUID, Type: "pdf", Title: "Matrix source", Status: "ready",
		KeyTopics: []byte(`[]`), CreatedBy: f.ownerID,
		BlobKey:        pgtype.Text{String: originalKey, Valid: true},
		EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
	})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "UPDATE sources SET extracted_blob_key = $2 WHERE id = $1", src.ID, extractedKey)
	require.NoError(t, err)
	f.srcID = src.ID.String()
	chunk, err := q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: src.ID, Position: 0, Text: "Mitochondria produce ATP for the cell.",
		Page: pgtype.Int4{Int32: 4, Valid: true}, CharStart: 0, CharEnd: 38,
	})
	require.NoError(t, err)
	f.chunkID = chunk.ID.String()
	vec := make([]float32, ingest.EmbeddingDim)
	vec[0] = 1
	_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
		ChunkID: chunk.ID, SourceID: src.ID, NotebookID: f.nbUUID,
		ChildIndex: 0, CharStart: 0, CharEnd: 38,
		Embedding:      pgvector.NewVector(vec),
		EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
	})
	require.NoError(t, err)

	seedPlainSource := func(title string) db.Source {
		row, err := q.CreateSource(ctx, db.CreateSourceParams{
			NotebookID: f.nbUUID, Type: "text", Title: title, Status: "ready",
			KeyTopics: []byte(`[]`), CreatedBy: f.ownerID,
		})
		require.NoError(t, err)
		return row
	}
	f.srcPatchID = seedPlainSource("Patch target").ID.String()
	f.srcDelOwner = seedPlainSource("Delete owner source").ID.String()
	f.srcDelMember = seedPlainSource("Delete member source").ID.String()

	// Owner note + disposable notes (delete targets per role).
	seedNote := func(author pgtype.UUID, title string) db.Note {
		content := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"matrix note body"}]}]}`
		row, err := q.CreateNote(ctx, db.CreateNoteParams{
			NotebookID: f.nbUUID, AuthorID: author, Title: title,
			Content: []byte(content), PlainText: "matrix note body",
		})
		require.NoError(t, err)
		return row
	}
	f.noteID = seedNote(f.ownerID, "Matrix note").ID.String()
	f.noteDelOwner = seedNote(f.ownerID, "Delete owner note").ID.String()
	f.noteDelMember = seedNote(f.memberID, "Delete member note").ID.String()

	// Highlights: owner's, recipient's own (seeded: recipients
	// cannot create via the API, which is itself a matrix row), and
	// a disposable owner highlight for the delete block.
	seedHighlight := func(user pgtype.UUID, quote string) db.Highlight {
		anchor := fmt.Sprintf(`{"quote":%q,"page":1,"start":0,"end":12}`, quote)
		row, err := q.CreateHighlight(ctx, db.CreateHighlightParams{
			SourceID: src.ID, UserID: user, Color: "crimson", Anchor: []byte(anchor),
		})
		require.NoError(t, err)
		return row
	}
	f.hlOwner = seedHighlight(f.ownerID, "Mitochondria").ID.String()
	f.hlRecip = seedHighlight(f.recipientID, "produce ATP").ID.String()
	f.hlOwnerD = seedHighlight(f.ownerID, "for the cell").ID.String()

	// Chats: owner's main chat (API-created, with a seeded assistant
	// message for save-as-note), plus member/recipient own chats
	// with seeded assistant messages.
	code, body = f.owner.do(http.MethodPost, "/api/v1/notebooks/"+f.nbID+"/chats", `{}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var chatRow struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &chatRow))
	f.chatID = chatRow.ID
	seedAssistant := func(user pgtype.UUID) string {
		chat, err := q.CreateChat(ctx, db.CreateChatParams{
			NotebookID: f.nbUUID, UserID: user, Title: "Seeded chat",
		})
		require.NoError(t, err)
		msg, err := q.CreateMessage(ctx, db.CreateMessageParams{
			ChatID: chat.ID, Role: "assistant", Content: "Matrix answer [1].",
			Citations: []byte(`{"items":[]}`),
		})
		require.NoError(t, err)
		return msg.ID.String()
	}
	mainMsg, err := q.CreateMessage(ctx, db.CreateMessageParams{
		ChatID: authzUUID(t, f.chatID), Role: "assistant", Content: "Matrix answer [1].",
		Citations: []byte(`{"items":[]}`),
	})
	require.NoError(t, err)
	f.msgID = mainMsg.ID.String()
	f.msgMemberOwn = seedAssistant(f.memberID)
	f.msgRecipOwn = seedAssistant(f.recipientID)

	// Outputs: one ready, failed ones for the retry block (one per
	// allowed actor, since a retry consumes the failed state), and
	// disposable ones for the delete block.
	seedOutput := func(title, status, errText string) db.Output {
		payload := `{"body":"Matrix output body [1]","citations":[]}`
		row, err := q.CreateOutput(ctx, db.CreateOutputParams{
			NotebookID: f.nbUUID, CreatedBy: f.ownerID, Kind: "summary", Title: title,
			Language: "en", Payload: []byte(payload),
			SourceIds: []pgtype.UUID{src.ID},
			Version:   1, Status: status,
			Error: pgtype.Text{String: errText, Valid: errText != ""},
		})
		require.NoError(t, err)
		return row
	}
	f.outReady = seedOutput("Matrix output", "ready", "").ID.String()
	f.outFailedOwner = seedOutput("Failed owner output", "failed", "boom").ID.String()
	f.outFailedMem = seedOutput("Failed member output", "failed", "boom").ID.String()
	f.outDelOwner = seedOutput("Delete owner output", "ready", "").ID.String()
	f.outDelMember = seedOutput("Delete member output", "ready", "").ID.String()

	// One connection per authenticated user (connections are
	// account-scoped, not notebook-scoped; the foreign notebook
	// user still owns his own connection).
	f.connOwner = f.createConnection(f.owner, "sk-matrix-owner-1111")
	f.connMember = f.createConnection(f.member, "sk-matrix-member-2222")
	f.connRecipient = f.createConnection(f.recipient, "sk-matrix-recipient-3333")
	f.connForeign = f.createConnection(f.foreign, "sk-matrix-foreign-4444")
	return f
}

func (f *authzMatrix) signup(c *client, email, password string) string {
	f.t.Helper()
	code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
		fmt.Sprintf(`{"email":%q,"password":%q}`, email, password))
	require.Equal(f.t, http.StatusCreated, code, string(body))
	var u struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(f.t, json.Unmarshal(body, &u))
	return u.User.ID
}

func (f *authzMatrix) addAccess(user pgtype.UUID, role string) {
	f.t.Helper()
	_, err := f.q.CreateNotebookAccess(f.ctx, db.CreateNotebookAccessParams{
		NotebookID: f.nbUUID, UserID: user, Role: role, AddedBy: f.ownerID,
	})
	require.NoError(f.t, err)
}

func (f *authzMatrix) createConnection(c *client, apiKey string) string {
	f.t.Helper()
	code, body := c.do(http.MethodPost, "/api/v1/connections",
		fmt.Sprintf(`{"kind":"api_key","api_key":%q,"default_model":"fake-1"}`, apiKey))
	require.Equal(f.t, http.StatusCreated, code, string(body))
	assert.NotContains(f.t, string(body), apiKey)
	var conn struct {
		ID string `json:"id"`
	}
	require.NoError(f.t, json.Unmarshal(body, &conn))
	return conn.ID
}

func TestIntegrationAuthorizationMatrix(t *testing.T) {
	f := setupAuthzMatrix(t)
	nb := "/api/v1/notebooks/" + f.nbID
	src := "/api/v1/sources/" + f.srcID
	chat := "/api/v1/chats/" + f.chatID

	// --- Table-driven matrix: non-destructive routes, same
	// path/body for every role. want is [owner, member, recipient,
	// foreign, anon] in authzRoles order.
	type row struct {
		route, method, path, body string
		want                      [5]int
	}
	rows := []row{
		{"notebook get", http.MethodGet, nb, "", [5]int{200, 200, 200, 404, 401}},
		{"notebook patch (manage_access)", http.MethodPatch, nb, `{"title":"Authz matrix notebook"}`, [5]int{200, 403, 403, 404, 401}},
		{"sources list", http.MethodGet, nb + "/sources", "", [5]int{200, 200, 200, 404, 401}},
		{"source get", http.MethodGet, src, "", [5]int{200, 200, 200, 404, 401}},
		{"source content", http.MethodGet, src + "/content", "", [5]int{200, 200, 200, 404, 401}},
		{"source file download", http.MethodGet, src + "/file", "", [5]int{200, 200, 200, 404, 401}},
		{"source patch (add_source)", http.MethodPatch, "/api/v1/sources/" + f.srcPatchID, `{"title":"Patch target"}`, [5]int{200, 200, 403, 404, 401}},
		{"source summarize (generate)", http.MethodPost, src + "/summarize", "", [5]int{202, 202, 403, 404, 401}},
		{"source client-summary (generate)", http.MethodPost, src + "/summary/client", `{"summary":"mx summary","key_topics":["mx-topic"]}`, [5]int{200, 200, 403, 404, 401}},
		{"chats list (use)", http.MethodGet, nb + "/chats", "", [5]int{200, 200, 200, 404, 401}},
		{"chat create (use)", http.MethodPost, nb + "/chats", `{}`, [5]int{201, 201, 201, 404, 401}},
		{"messages list on owner's chat", http.MethodGet, chat + "/messages", "", [5]int{200, 404, 404, 404, 401}},
		{"message send on owner's chat", http.MethodPost, chat + "/messages", `{"content":"mitochondria ATP?"}`, [5]int{200, 404, 404, 404, 401}},
		{"client message on owner's chat", http.MethodPost, chat + "/messages/client", `{"user_content":"q","assistant_content":"a"}`, [5]int{201, 404, 404, 404, 401}},
		{"retrieve (use)", http.MethodPost, nb + "/retrieve", `{"query":"mitochondria ATP"}`, [5]int{200, 200, 200, 404, 401}},
		{"notes list", http.MethodGet, nb + "/notes", "", [5]int{200, 200, 200, 404, 401}},
		{"note create (edit_notes)", http.MethodPost, nb + "/notes", `{}`, [5]int{201, 201, 403, 404, 401}},
		{"note patch (edit_notes)", http.MethodPatch, "/api/v1/notes/" + f.noteID, `{"title":"Matrix note"}`, [5]int{200, 200, 403, 404, 401}},
		{"save-as-note owner's message", http.MethodPost, "/api/v1/messages/" + f.msgID + "/save-as-note", `{}`, [5]int{201, 404, 404, 404, 401}},
		{"source highlights list", http.MethodGet, src + "/highlights", "", [5]int{200, 200, 200, 404, 401}},
		{"notebook highlights list", http.MethodGet, nb + "/highlights", "", [5]int{200, 200, 200, 404, 401}},
		{"outputs list", http.MethodGet, nb + "/outputs", "", [5]int{200, 200, 200, 404, 401}},
		{"output generate (generate)", http.MethodPost, nb + "/outputs", `{"kind":"summary","language":"en"}`, [5]int{202, 202, 403, 404, 401}},
		{"output client-save (generate)", http.MethodPost, nb + "/outputs/client", `{"kind":"summary","title":"mx client output","payload":{"body":"mx client body"}}`, [5]int{201, 201, 403, 404, 401}},
		{"generation context (generate)", http.MethodGet, nb + "/generation-context", "", [5]int{200, 200, 403, 404, 401}},
		{"output regenerate (generate)", http.MethodPost, "/api/v1/outputs/" + f.outReady + "/regenerate", `{}`, [5]int{202, 202, 403, 404, 401}},
		// Account-level (not notebook-scoped): any signed-in user.
		{"app config", http.MethodGet, "/api/v1/config", "", [5]int{200, 200, 200, 200, 401}},
	}
	for _, r := range rows {
		for i, role := range authzRoles {
			f.expect(f.actor(role), r.method, r.path, r.body, r.want[i], r.route+" as "+role)
		}
	}

	// --- List bodies: inclusion for members, exclusion for others.
	body := f.expect(f.owner, http.MethodGet, "/api/v1/notebooks", "", 200, "owner notebook list")
	assert.Contains(t, string(body), f.nbID)
	for _, role := range []string{"member", "recipient"} {
		body = f.expect(f.actor(role), http.MethodGet, "/api/v1/notebooks", "", 200, role+" notebook list")
		assert.Contains(t, string(body), f.nbID, role+" shares the notebook")
	}
	body = f.expect(f.foreign, http.MethodGet, "/api/v1/notebooks", "", 200, "foreign notebook list")
	assert.NotContains(t, string(body), f.nbID)
	f.expect(f.anon, http.MethodGet, "/api/v1/notebooks", "", 401, "anon notebook list")

	body = f.expect(f.owner, http.MethodGet, nb+"/outputs", "", 200, "owner outputs list")
	assert.Contains(t, string(body), f.outReady)
	body = f.expect(f.owner, http.MethodGet, nb+"/notes", "", 200, "owner notes list")
	assert.Contains(t, string(body), f.noteID, "notes are notebook-shared (view)")
	body = f.expect(f.recipient, http.MethodGet, nb+"/notes", "", 200, "recipient notes list")
	assert.Contains(t, string(body), f.noteID, "recipient may read shared notes")

	// Source file download serves the original bytes as a PDF
	// attachment for a viewer.
	code, dlBody := f.owner.do(http.MethodGet, src+"/file", "")
	require.Equal(t, http.StatusOK, code, string(dlBody))
	assert.Contains(t, string(dlBody), "%PDF-1.4 matrix original bytes")

	// --- Own-chat flows: every notebook role may chat in a chat it
	// owns; chats stay per-user.
	for _, role := range []string{"owner", "member", "recipient"} {
		c := f.actor(role)
		body = f.expect(c, http.MethodPost, nb+"/chats", `{}`, 201, role+" create own chat")
		var created struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		own := "/api/v1/chats/" + created.ID
		f.expect(c, http.MethodGet, own+"/messages", "", 200, role+" list own messages")
		sent := f.expect(c, http.MethodPost, own+"/messages", `{"content":"mitochondria ATP?"}`, 200, role+" send to own chat")
		assert.Contains(t, string(sent), "event: done", role+" streamed answer completes")
		f.expect(c, http.MethodPost, own+"/messages/client",
			`{"user_content":"q2","assistant_content":"mx client answer"}`, 201, role+" client-save to own chat")
		listed := f.expect(c, http.MethodGet, nb+"/chats", "", 200, role+" list chats")
		assert.Contains(t, string(listed), created.ID)
		if role != "owner" {
			assert.NotContains(t, string(listed), f.chatID, role+" must not see the owner's chat")
		}
		// Delete own chat (allowed), then it is gone.
		f.expect(c, http.MethodDelete, own, "", 204, role+" delete own chat")
		f.expect(c, http.MethodGet, own+"/messages", "", 404, role+" deleted chat is gone")
	}
	// Cross-user chat deletion never leaks (404, owner's chat intact).
	for _, role := range []string{"member", "recipient", "foreign"} {
		f.expect(f.actor(role), http.MethodDelete, chat, "", 404, role+" delete owner's chat")
	}
	f.expect(f.anon, http.MethodDelete, chat, "", 401, "anon delete chat")
	f.expect(f.owner, http.MethodGet, chat+"/messages", "", 200, "owner chat survives cross-user deletes")

	// --- Save-as-note on the caller's OWN message: notebook role
	// decides (edit_notes), unlike the owner's-message row above
	// where member/recipient get 404 on the foreign chat.
	f.expect(f.member, http.MethodPost, "/api/v1/messages/"+f.msgMemberOwn+"/save-as-note", `{}`, 201, "member save own message as note")
	f.expect(f.recipient, http.MethodPost, "/api/v1/messages/"+f.msgRecipOwn+"/save-as-note", `{}`, 403, "recipient save own message as note")
	f.expect(f.foreign, http.MethodPost, "/api/v1/messages/"+f.msgMemberOwn+"/save-as-note", `{}`, 404, "foreign save member message as note")

	// --- Highlights: create/patch/delete are personal. Another
	// user's highlight is 404 even with notebook access; the
	// recipient's OWN highlight is 403 because creating/editing
	// highlights needs edit_notes.
	hlBody := `{"color":"crimson","anchor":{"quote":"Mitochondria","prefix":"","suffix":" produce","page":1,"start":0,"end":12}}`
	body = f.expect(f.owner, http.MethodPost, src+"/highlights", hlBody, 201, "owner create highlight")
	var hlCreated struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &hlCreated))
	hlOwnerAPI := hlCreated.ID
	body = f.expect(f.member, http.MethodPost, src+"/highlights", hlBody, 201, "member create highlight")
	require.NoError(t, json.Unmarshal(body, &hlCreated))
	hlMember := hlCreated.ID
	f.expect(f.recipient, http.MethodPost, src+"/highlights", hlBody, 403, "recipient create highlight")
	f.expect(f.foreign, http.MethodPost, src+"/highlights", hlBody, 404, "foreign create highlight")
	f.expect(f.anon, http.MethodPost, src+"/highlights", hlBody, 401, "anon create highlight")

	body = f.expect(f.owner, http.MethodGet, src+"/highlights", "", 200, "owner list own highlights")
	assert.Contains(t, string(body), hlOwnerAPI)
	body = f.expect(f.member, http.MethodGet, src+"/highlights", "", 200, "member list own highlights")
	assert.Contains(t, string(body), hlMember)
	assert.NotContains(t, string(body), hlOwnerAPI, "highlights are personal")
	body = f.expect(f.recipient, http.MethodGet, src+"/highlights", "", 200, "recipient list own highlights")
	assert.Contains(t, string(body), f.hlRecip)
	assert.NotContains(t, string(body), hlOwnerAPI, "highlights are personal")
	body = f.expect(f.owner, http.MethodGet, nb+"/highlights", "", 200, "owner notebook highlights")
	assert.Contains(t, string(body), hlOwnerAPI)
	body = f.expect(f.member, http.MethodGet, nb+"/highlights", "", 200, "member notebook highlights")
	assert.NotContains(t, string(body), hlOwnerAPI, "notebook highlights stay personal")

	f.expect(f.member, http.MethodPatch, "/api/v1/highlights/"+hlOwnerAPI, `{"color":"amber"}`, 404, "member patch owner's highlight")
	f.expect(f.recipient, http.MethodPatch, "/api/v1/highlights/"+hlOwnerAPI, `{"color":"amber"}`, 404, "recipient patch owner's highlight")
	f.expect(f.foreign, http.MethodPatch, "/api/v1/highlights/"+hlOwnerAPI, `{"color":"amber"}`, 404, "foreign patch owner's highlight")
	f.expect(f.anon, http.MethodPatch, "/api/v1/highlights/"+hlOwnerAPI, `{"color":"amber"}`, 401, "anon patch highlight")
	f.expect(f.member, http.MethodPatch, "/api/v1/highlights/"+hlMember, `{"color":"violet"}`, 200, "member patch own highlight")
	f.expect(f.recipient, http.MethodPatch, "/api/v1/highlights/"+f.hlRecip, `{"color":"amber"}`, 403, "recipient patch own highlight")
	f.expect(f.owner, http.MethodPatch, "/api/v1/highlights/"+hlOwnerAPI, `{"color":"sky"}`, 200, "owner patch own highlight")

	f.expect(f.recipient, http.MethodDelete, "/api/v1/highlights/"+f.hlRecip, "", 403, "recipient delete own highlight")
	f.expect(f.member, http.MethodDelete, "/api/v1/highlights/"+hlOwnerAPI, "", 404, "member delete owner's highlight")
	f.expect(f.foreign, http.MethodDelete, "/api/v1/highlights/"+hlOwnerAPI, "", 404, "foreign delete owner's highlight")
	f.expect(f.anon, http.MethodDelete, "/api/v1/highlights/"+hlOwnerAPI, "", 401, "anon delete highlight")
	f.expect(f.member, http.MethodDelete, "/api/v1/highlights/"+hlMember, "", 204, "member delete own highlight")
	f.expect(f.owner, http.MethodDelete, "/api/v1/highlights/"+f.hlOwnerD, "", 204, "owner delete own highlight")

	// --- Sources: multipart create per role, then upload sniffing
	// (owner, authorization already satisfied) and deletes.
	for _, tc := range []struct {
		role string
		want int
	}{
		{"owner", 202}, {"member", 202}, {"recipient", 403}, {"foreign", 404}, {"anon", 401},
	} {
		code, resp := f.actor(tc.role).doMultipart(nb+"/sources",
			map[string]string{"type": "text", "title": "mx text source", "text": "mx body"}, "", nil)
		assert.Equal(t, tc.want, code, "source create as %s: %s", tc.role, string(resp))
	}
	// A small file with real PDF magic bytes passes sniffing...
	code, resp := f.owner.doMultipart(nb+"/sources",
		map[string]string{"type": "pdf"}, "ok.pdf", []byte("%PDF-1.4 tiny"))
	assert.Equal(t, http.StatusAccepted, code, string(resp))
	// ...HTML/script bytes named .pdf do not...
	code, _ = f.owner.doMultipart(nb+"/sources",
		map[string]string{"type": "pdf"}, "evil.pdf", []byte("<script>alert(1)</script>"))
	assert.Equal(t, http.StatusBadRequest, code, "non-PDF magic bytes with a .pdf name must be rejected")
	// ...and a %PDF- file over the size cap does not either. (The
	// "not a pdf" named-file case is covered in
	// sources_integration_test.go.)
	code, _ = f.owner.doMultipart(nb+"/sources",
		map[string]string{"type": "pdf"}, "big.pdf", append([]byte("%PDF-"), bytes.Repeat([]byte("x"), 2048)...))
	assert.Equal(t, http.StatusBadRequest, code, "oversize PDF must be rejected")

	f.expect(f.recipient, http.MethodDelete, "/api/v1/sources/"+f.srcDelOwner, "", 403, "recipient delete source")
	f.expect(f.foreign, http.MethodDelete, "/api/v1/sources/"+f.srcDelOwner, "", 404, "foreign delete source")
	f.expect(f.anon, http.MethodDelete, "/api/v1/sources/"+f.srcDelOwner, "", 401, "anon delete source")
	f.expect(f.member, http.MethodDelete, "/api/v1/sources/"+f.srcDelMember, "", 204, "member delete source")
	f.expect(f.owner, http.MethodDelete, "/api/v1/sources/"+f.srcDelOwner, "", 204, "owner delete source")
	f.expect(f.owner, http.MethodGet, "/api/v1/sources/"+f.srcDelOwner, "", 404, "deleted source is gone")

	// --- Outputs: retry consumes a failed row (dedicated rows per
	// allowed actor), delete uses disposable rows.
	f.expect(f.recipient, http.MethodPost, "/api/v1/outputs/"+f.outFailedOwner+"/retry", `{}`, 403, "recipient retry output")
	f.expect(f.foreign, http.MethodPost, "/api/v1/outputs/"+f.outFailedOwner+"/retry", `{}`, 404, "foreign retry output")
	f.expect(f.anon, http.MethodPost, "/api/v1/outputs/"+f.outFailedOwner+"/retry", `{}`, 401, "anon retry output")
	f.expect(f.member, http.MethodPost, "/api/v1/outputs/"+f.outFailedMem+"/retry", `{}`, 202, "member retry output")
	f.expect(f.owner, http.MethodPost, "/api/v1/outputs/"+f.outFailedOwner+"/retry", `{}`, 202, "owner retry output")

	f.expect(f.recipient, http.MethodDelete, "/api/v1/outputs/"+f.outDelOwner, "", 403, "recipient delete output")
	f.expect(f.foreign, http.MethodDelete, "/api/v1/outputs/"+f.outDelOwner, "", 404, "foreign delete output")
	f.expect(f.anon, http.MethodDelete, "/api/v1/outputs/"+f.outDelOwner, "", 401, "anon delete output")
	f.expect(f.member, http.MethodDelete, "/api/v1/outputs/"+f.outDelMember, "", 204, "member delete output")
	f.expect(f.owner, http.MethodDelete, "/api/v1/outputs/"+f.outDelOwner, "", 204, "owner delete output")

	// --- Notes delete (disposable rows; patch was table-driven).
	f.expect(f.recipient, http.MethodDelete, "/api/v1/notes/"+f.noteDelOwner, "", 403, "recipient delete note")
	f.expect(f.foreign, http.MethodDelete, "/api/v1/notes/"+f.noteDelOwner, "", 404, "foreign delete note")
	f.expect(f.anon, http.MethodDelete, "/api/v1/notes/"+f.noteDelOwner, "", 401, "anon delete note")
	f.expect(f.member, http.MethodDelete, "/api/v1/notes/"+f.noteDelMember, "", 204, "member delete note")
	f.expect(f.owner, http.MethodDelete, "/api/v1/notes/"+f.noteDelOwner, "", 204, "owner delete note")

	// --- Notebook delete (manage_access): disposable notebook,
	// denied actors first, owner last; the main notebook survives.
	code, body = f.owner.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Delete matrix notebook"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var delNB struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &delNB))
	delUUID := authzUUID(t, delNB.ID)
	for user, role := range map[pgtype.UUID]string{f.memberID: "member", f.recipientID: "recipient"} {
		_, err := f.q.CreateNotebookAccess(f.ctx, db.CreateNotebookAccessParams{
			NotebookID: delUUID, UserID: user, Role: role, AddedBy: f.ownerID,
		})
		require.NoError(t, err)
	}
	delPath := "/api/v1/notebooks/" + delNB.ID
	f.expect(f.member, http.MethodDelete, delPath, "", 403, "member delete notebook")
	f.expect(f.recipient, http.MethodDelete, delPath, "", 403, "recipient delete notebook")
	f.expect(f.foreign, http.MethodDelete, delPath, "", 404, "foreign delete notebook")
	f.expect(f.anon, http.MethodDelete, delPath, "", 401, "anon delete notebook")
	f.expect(f.owner, http.MethodDelete, delPath, "", 204, "owner delete notebook")
	f.expect(f.owner, http.MethodGet, delPath, "", 404, "deleted notebook is gone")
	f.expect(f.owner, http.MethodGet, nb, "", 200, "main notebook survives denied deletes")

	// --- Connections: account-scoped ownership. A foreign
	// connection id is 404 for every other signed-in user; lists
	// only ever contain the caller's own.
	body = f.expect(f.owner, http.MethodGet, "/api/v1/connections", "", 200, "owner list connections")
	assert.Contains(t, string(body), f.connOwner)
	assert.NotContains(t, string(body), f.connMember, "connection lists are per-user")
	body = f.expect(f.member, http.MethodGet, "/api/v1/connections", "", 200, "member list connections")
	assert.Contains(t, string(body), f.connMember)
	assert.NotContains(t, string(body), f.connOwner)
	body = f.expect(f.foreign, http.MethodGet, "/api/v1/connections", "", 200, "foreign list connections")
	assert.Contains(t, string(body), f.connForeign)
	assert.NotContains(t, string(body), f.connOwner)
	f.expect(f.anon, http.MethodGet, "/api/v1/connections", "", 401, "anon list connections")

	extraKey := "sk-matrix-extra-7777"
	code, body = f.owner.do(http.MethodPost, "/api/v1/connections",
		fmt.Sprintf(`{"kind":"api_key","api_key":%q,"default_model":"fake-1"}`, extraKey))
	require.Equal(t, http.StatusCreated, code, string(body))
	assert.NotContains(t, string(body), extraKey, "create must not echo the key")
	var extraConn struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &extraConn))

	for _, role := range []string{"member", "recipient", "foreign"} {
		f.expect(f.actor(role), http.MethodPatch, "/api/v1/connections/"+f.connOwner, `{"default_model":"evil"}`, 404, role+" patch owner's connection")
		f.expect(f.actor(role), http.MethodPost, "/api/v1/connections/"+f.connOwner+"/test", "", 404, role+" test owner's connection")
		f.expect(f.actor(role), http.MethodGet, "/api/v1/connections/"+f.connOwner+"/models", "", 404, role+" list owner's connection models")
	}
	f.expect(f.anon, http.MethodPatch, "/api/v1/connections/"+f.connOwner, `{"default_model":"evil"}`, 401, "anon patch connection")
	f.expect(f.anon, http.MethodPost, "/api/v1/connections/"+f.connOwner+"/test", "", 401, "anon test connection")
	f.expect(f.anon, http.MethodGet, "/api/v1/connections/"+f.connOwner+"/models", "", 401, "anon models")

	f.expect(f.owner, http.MethodPatch, "/api/v1/connections/"+f.connOwner, `{"default_model":"fake-1"}`, 200, "owner patch own connection")
	f.expect(f.member, http.MethodPatch, "/api/v1/connections/"+f.connMember, `{"default_model":"fake-1"}`, 200, "member patch own connection")
	body = f.expect(f.owner, http.MethodPost, "/api/v1/connections/"+f.connOwner+"/test", "", 200, "owner test own connection")
	assert.Contains(t, string(body), "fake-1")
	body = f.expect(f.owner, http.MethodGet, "/api/v1/connections/"+f.connOwner+"/models", "", 200, "owner models own connection")
	assert.Contains(t, string(body), "fake-1")
	f.expect(f.owner, http.MethodGet, "/api/v1/usage/today", "", 200, "owner usage today")
	f.expect(f.member, http.MethodGet, "/api/v1/usage/today", "", 200, "member usage today")
	f.expect(f.anon, http.MethodGet, "/api/v1/usage/today", "", 401, "anon usage today")
	// OAuth starts/callbacks reject unauthenticated callers before
	// any state handling (authenticated flows are covered by the
	// connections/OAuth tests named at the top of this file).
	f.expect(f.anon, http.MethodGet, "/api/v1/connections/openrouter/start", "", 401, "anon openrouter start")
	f.expect(f.anon, http.MethodGet, "/api/v1/connections/chatgpt/start", "", 401, "anon chatgpt start")
	f.expect(f.anon, http.MethodGet, "/api/v1/connections/openrouter/callback?code=x&state=y", "", 401, "anon openrouter callback")

	f.expect(f.member, http.MethodDelete, "/api/v1/connections/"+extraConn.ID, "", 404, "member delete owner's connection")
	f.expect(f.foreign, http.MethodDelete, "/api/v1/connections/"+extraConn.ID, "", 404, "foreign delete owner's connection")
	f.expect(f.anon, http.MethodDelete, "/api/v1/connections/"+extraConn.ID, "", 401, "anon delete connection")
	f.expect(f.owner, http.MethodDelete, "/api/v1/connections/"+extraConn.ID, "", 204, "owner delete own connection")

	// --- Account: /me, export (own owned notebooks only), and the
	// delete-me guards (success cascade is chunk A's test).
	for _, tc := range []struct{ role, email string }{
		{"owner", f.ownerMail}, {"member", f.memberMail},
		{"recipient", "recipient-authz@example.com"}, {"foreign", "foreign-authz@example.com"},
	} {
		body = f.expect(f.actor(tc.role), http.MethodGet, "/api/v1/me", "", 200, tc.role+" get me")
		assert.Contains(t, string(body), tc.email)
	}
	f.expect(f.anon, http.MethodGet, "/api/v1/me", "", 401, "anon get me")
	body = f.expect(f.member, http.MethodPatch, "/api/v1/me", `{"display_name":"Member Mx"}`, 200, "member patch me")
	assert.Contains(t, string(body), "Member Mx")
	f.expect(f.anon, http.MethodPatch, "/api/v1/me", `{"display_name":"x"}`, 401, "anon patch me")

	body = f.expect(f.owner, http.MethodGet, "/api/v1/me/export", "", 200, "owner export")
	assert.Contains(t, string(body), "Authz matrix notebook")
	assert.Contains(t, string(body), "Matrix source")
	for _, role := range []string{"member", "recipient", "foreign"} {
		body = f.expect(f.actor(role), http.MethodGet, "/api/v1/me/export", "", 200, role+" export")
		assert.NotContains(t, string(body), "Authz matrix notebook",
			"%s owns no notebook here; export must not include the owner's", role)
	}
	f.expect(f.anon, http.MethodGet, "/api/v1/me/export", "", 401, "anon export")
	f.expect(f.anon, http.MethodDelete, "/api/v1/me", fmt.Sprintf(`{"password":%q}`, authzMemberPassword), 401, "anon delete me")
	f.expect(f.member, http.MethodDelete, "/api/v1/me", `{"password":"wrong password 999"}`, 401, "member delete me wrong password")
	f.expect(f.member, http.MethodGet, "/api/v1/me", "", 200, "member survives wrong-password delete")

	// --- Secrets pass (router 2: real provider adapter against a
	// stub upstream that echoes the credential back in its error
	// body). The marker key and the owner's password must appear in
	// no response body, no log line, and no event payload.
	f.assertSecretsNeverLeak()
}

// assertSecretsNeverLeak triggers representative error paths with
// marker secrets through a real-adapter router and asserts the
// markers reach none of: response bodies, captured logs, or the
// events table. Chunk A's export test already proves the export
// payload carries no credential material for its own key; this
// pass extends that to connections list/create/patch responses,
// the SSE/provider error paths, and the log/event stores.
func (f *authzMatrix) assertSecretsNeverLeak() {
	t := f.t
	marker := authzMarkerKey

	// Stub upstream: echoes the presented credential in a 401 body,
	// the way a careless provider error might.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"error":{"message":"invalid api key %s for this account"}}`, key)
	}))
	defer upstream.Close()

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 21)
	}
	router2 := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(f.logBuf, nil)),
		DB:            f.pool,
		Pool:          f.pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		MasterKey:  masterKey,
		SSRFGuard:  &providers.SSRFGuard{AllowPrivate: true, AllowHTTPToLoopback: true},
		Blobs:      f.blobs,
		Enqueuer:   f.enq,
		Embedder:   basisEmbedder{},
		RateLimits: httpapi.RateLimitConfig{ChatLimit: 10000, GenerationLimit: 10000, RetrieveLimit: 10000, IngestLimit: 10000},
		// No ProviderFactory: the real openai_chat adapter runs
		// against the stub upstream above.
	})
	owner2 := &client{t: t, router: router2, cookie: f.owner.cookie}
	anon2 := &client{t: t, router: router2}

	var bodies []string
	do2 := func(c *client, method, path, body string) (int, []byte) {
		code, resp := c.do(method, path, body)
		bodies = append(bodies, string(resp))
		return code, resp
	}

	// Create the marker connection (also: create response, list and
	// patch responses must never carry the key).
	code, resp := do2(owner2, http.MethodPost, "/api/v1/connections",
		fmt.Sprintf(`{"kind":"meta","api_key":%q,"base_url":%q,"default_model":"mx-model"}`, marker, upstream.URL))
	require.Equal(t, http.StatusCreated, code, string(resp))
	var conn struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(resp, &conn))

	// Provider error paths: test + models return the scrubbed 401.
	code, _ = do2(owner2, http.MethodPost, "/api/v1/connections/"+conn.ID+"/test", "")
	assert.Equal(t, http.StatusUnauthorized, code, "test against auth-failing upstream")
	code, _ = do2(owner2, http.MethodGet, "/api/v1/connections/"+conn.ID+"/models", "")
	assert.Equal(t, http.StatusUnauthorized, code, "models against auth-failing upstream")

	// Chat SSE error path on the owner's main chat, explicitly on
	// the marker connection.
	code, resp = do2(owner2, http.MethodPost, "/api/v1/chats/"+f.chatID+"/messages",
		fmt.Sprintf(`{"content":"mitochondria ATP?","connection_id":%q}`, conn.ID))
	require.Equal(t, http.StatusOK, code, string(resp))
	assert.Contains(t, string(resp), "auth_failed", "chat provider error maps to a typed SSE error")

	code, _ = do2(owner2, http.MethodPatch, "/api/v1/connections/"+conn.ID, `{"default_model":"mx-model-2"}`)
	assert.Equal(t, http.StatusOK, code)
	code, _ = do2(owner2, http.MethodGet, "/api/v1/connections", "")
	assert.Equal(t, http.StatusOK, code)
	code, _ = do2(owner2, http.MethodGet, "/api/v1/me/export", "")
	assert.Equal(t, http.StatusOK, code)
	code, _ = do2(owner2, http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusOK, code)

	// Password-shaped error paths: failed login and wrong-password
	// account deletion, both presenting the marker as the password.
	code, _ = do2(anon2, http.MethodPost, "/api/v1/auth/login",
		fmt.Sprintf(`{"email":%q,"password":%q}`, f.ownerMail, marker))
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = do2(owner2, http.MethodDelete, "/api/v1/me",
		fmt.Sprintf(`{"password":%q}`, marker))
	assert.Equal(t, http.StatusUnauthorized, code, "wrong-password deletion is rejected")
	code, _ = do2(owner2, http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusOK, code, "account survives wrong-password deletion")

	ownerRow, err := f.q.GetUser(f.ctx, f.ownerID)
	require.NoError(t, err)
	secrets := []string{marker, authzOwnerPassword, ownerRow.PasswordHash}
	joined := strings.Join(bodies, "\n")
	for _, secret := range secrets {
		assert.NotContains(t, joined, secret, "secret must not appear in any response body")
		assert.NotContains(t, f.logBuf.String(), secret, "secret must not appear in logs")
	}
	// Event payloads are scanned in Go (not SQL LIKE) so a secret
	// containing LIKE wildcards cannot cause false matches.
	rows, err := f.pool.Query(f.ctx,
		"SELECT payload::text FROM events WHERE user_id = $1", f.ownerID)
	require.NoError(t, err)
	defer rows.Close()
	for rows.Next() {
		var payload *string
		require.NoError(t, rows.Scan(&payload))
		if payload == nil {
			continue
		}
		for _, secret := range secrets {
			assert.NotContains(t, *payload, secret, "secret must not appear in event payloads")
		}
	}
	require.NoError(t, rows.Err())
}
