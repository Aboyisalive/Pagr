// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/websearch"
)

// fakeChatProvider is the deterministic provider behind ProviderFactory:
// canned response or typed error, captures requests, and can block
// mid-stream to prove client cancellation reaches the provider call.
type fakeChatProvider struct {
	mu        sync.Mutex
	response  string
	err       error
	block     bool
	cancelled bool
	calls     int
	lastReq   providers.ChatRequest
}

func (f *fakeChatProvider) Kind() providers.ProviderKind { return providers.KindOpenAIChat }
func (f *fakeChatProvider) Capabilities() providers.Capabilities {
	return providers.Capabilities{Streaming: true}
}
func (f *fakeChatProvider) Complete(context.Context, providers.ChatRequest) (*providers.Completion, error) {
	return nil, fmt.Errorf("not used")
}
func (f *fakeChatProvider) ListModels(context.Context) ([]providers.Model, error) {
	return []providers.Model{{ID: "fake-1"}}, nil
}
func (f *fakeChatProvider) Chat(ctx context.Context, req providers.ChatRequest) (<-chan providers.StreamEvent, error) {
	f.mu.Lock()
	f.calls++
	f.lastReq = req
	response, err, block := f.response, f.err, f.block
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make(chan providers.StreamEvent, 16)
	go func() {
		defer close(out)
		for _, piece := range strings.SplitAfter(response, " ") {
			if piece == "" {
				continue
			}
			select {
			case out <- providers.StreamEvent{Text: piece}:
			case <-ctx.Done():
				f.mu.Lock()
				f.cancelled = true
				f.mu.Unlock()
				return
			}
			if block {
				<-ctx.Done()
				f.mu.Lock()
				f.cancelled = true
				f.mu.Unlock()
				return
			}
		}
		out <- providers.StreamEvent{Done: true, Usage: providers.Usage{InputTokens: 11, OutputTokens: 7}}
	}()
	return out, nil
}

func (f *fakeChatProvider) set(response string, err error, block bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.response, f.err, f.block = response, err, block
}

func (f *fakeChatProvider) snapshot() (int, providers.ChatRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.lastReq, f.cancelled
}

// fakeWebSearcher is the deterministic websearch.Searcher behind
// Options.WebSearcher: canned results or error, records queries so
// tests can prove only the question text is sent to search.
type fakeWebSearcher struct {
	mu      sync.Mutex
	results []websearch.Result
	err     error
	queries []string
}

func (f *fakeWebSearcher) Search(_ context.Context, query string, _ int) ([]websearch.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	if f.err != nil {
		return nil, f.err
	}
	return append([]websearch.Result(nil), f.results...), nil
}

func (f *fakeWebSearcher) set(results []websearch.Result, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results, f.err = results, err
}

func (f *fakeWebSearcher) snapshotQueries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queries...)
}

var mitoWebResults = []websearch.Result{
	{N: 1, Title: "Mitochondrion - Wikipedia", URL: "https://en.wikipedia.org/wiki/Mitochondrion", Snippet: "Produces most of the cell's ATP."},
}

type sseFrame struct {
	Event string
	Data  map[string]any
}

func parseSSE(t *testing.T, body []byte) []sseFrame {
	t.Helper()
	var frames []sseFrame
	var event string
	for _, line := range strings.Split(string(body), "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			var data map[string]any
			require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &data), line)
			frames = append(frames, sseFrame{Event: event, Data: data})
		}
	}
	return frames
}

func sseText(frames []sseFrame) string {
	var b strings.Builder
	for _, f := range frames {
		if f.Event == "token" {
			b.WriteString(f.Data["text"].(string))
		}
	}
	return b.String()
}

func lastFrame(t *testing.T, frames []sseFrame, event string) map[string]any {
	t.Helper()
	for i := len(frames) - 1; i >= 0; i-- {
		if frames[i].Event == event {
			return frames[i].Data
		}
	}
	t.Fatalf("no %s frame in %v", event, frames)
	return nil
}

// TestIntegrationCitedChat covers Phase 5B end to end on real pgvector
// Postgres with a fake provider + basis embedder + fake web searcher:
// grounded web-checked SSE with citations, permissions,
// no-connection/no-model 422s, provider error mapping, from-web
// answers (zero sources and below threshold), search-failure
// degradation, the disabled-web refusal, the on-device client
// endpoint, and cancellation.
func TestIntegrationCitedChat(t *testing.T) {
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

	// Phase 9: the first turn below sends a selection with source_id,
	// so the selection is citation [1] and the chunk hit is [2].
	fake := &fakeChatProvider{response: "Mitochondria produce ATP [2]. Bogus claim [7]."}
	searcher := &fakeWebSearcher{results: mitoWebResults}
	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 3)
	}
	opts := httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		MasterKey:  masterKey,
		Embedder:   basisEmbedder{},
		ProviderFactory: func(providers.Config) (providers.Provider, error) {
			return fake, nil
		},
		WebCrossReference: true,
		WebSearcher:       searcher,
	}
	router := httpapi.NewRouter(opts)
	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}
	carol := &client{t: t, router: router}

	signup := func(c *client, email string) {
		code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
			fmt.Sprintf(`{"email":%q,"password":"not-a-real-password-test-fixture"}`, email))
		require.Equal(t, http.StatusCreated, code, string(body))
	}
	signup(alice, "alice@example.com")
	signup(bob, "bob@example.com")
	signup(carol, "carol@example.com")

	code, body := alice.do(http.MethodPost, "/api/v1/notebooks",
		`{"title":"Biology","instructions":"Explain like a tutor.","output_language":"fr"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	notebookID := pgtype.UUID{Valid: true}
	require.NoError(t, notebookID.Scan(nb.ID))

	seedSource := func(title, text string, basis int) (db.Source, db.Chunk) {
		src, err := q.CreateSource(ctx, db.CreateSourceParams{
			NotebookID: notebookID, Type: "text", Title: title, Status: "ready",
			KeyTopics: []byte(`[]`), EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
		})
		require.NoError(t, err)
		chunk, err := q.CreateChunk(ctx, db.CreateChunkParams{
			SourceID: src.ID, Position: 0, Text: text,
			Page: pgtype.Int4{Int32: 4, Valid: true}, CharStart: 0, CharEnd: int32(len(text)),
		})
		require.NoError(t, err)
		vec := make([]float32, ingest.EmbeddingDim)
		vec[basis] = 1
		_, err = q.CreateChunkEmbedding(ctx, db.CreateChunkEmbeddingParams{
			ChunkID: chunk.ID, SourceID: src.ID, NotebookID: notebookID,
			ChildIndex: 0, CharStart: 0, CharEnd: int32(len(text)),
			Embedding:      pgvector.NewVector(vec),
			EmbeddingModel: pgtype.Text{String: "test-model", Valid: true},
		})
		require.NoError(t, err)
		return src, chunk
	}
	cellsSrc, cellsChunk := seedSource("Cells paper", "Mitochondria produce ATP for the cell.", 0)
	_, _ = seedSource("Plants paper", "Photosynthesis converts sunlight into sugars.", 1)

	connect := func(c *client, model string) string {
		payload := `{"kind":"api_key","api_key":"sk-test-1234"}`
		if model != "" {
			payload = fmt.Sprintf(`{"kind":"api_key","api_key":"sk-test-1234","default_model":%q}`, model)
		}
		code, body := c.do(http.MethodPost, "/api/v1/connections", payload)
		require.Equal(t, http.StatusCreated, code, string(body))
		var conn struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &conn))
		return conn.ID
	}
	aliceConn := connect(alice, "fake-1")

	createChat := func(c *client, notebook string) string {
		code, body := c.do(http.MethodPost, "/api/v1/notebooks/"+notebook+"/chats", `{}`)
		require.Equal(t, http.StatusCreated, code, string(body))
		var chatRow struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &chatRow))
		return chatRow.ID
	}
	chatID := createChat(alice, nb.ID)
	messagesPath := "/api/v1/chats/" + chatID + "/messages"

	// --- Grounded answer: only the selected source in the prompt. ---
	code, body = alice.do(http.MethodPost, messagesPath, fmt.Sprintf(
		`{"content":"What do mitochondria do?","source_ids":[%q],"selection":{"text":"selected ATP passage","source_id":%q}}`,
		cellsSrc.ID.String(), cellsSrc.ID.String()))
	require.Equal(t, http.StatusOK, code, string(body))
	frames := parseSSE(t, body)
	require.NotEmpty(t, frames)
	assert.Equal(t, "token", frames[0].Event)
	assert.Equal(t, "citations", frames[len(frames)-2].Event)
	assert.Equal(t, "done", frames[len(frames)-1].Event)
	assert.Contains(t, sseText(frames), "Mitochondria produce ATP [2]")
	citations := lastFrame(t, frames, "citations")["items"].([]any)
	require.Len(t, citations, 1, "invalid [7] marker dropped, [2] (the chunk, after selection [1]) kept")
	item := citations[0].(map[string]any)
	assert.EqualValues(t, 2, item["n"])
	assert.Equal(t, cellsChunk.ID.String(), item["chunk_id"])
	assert.Equal(t, "Cells paper", item["source_title"])
	assert.EqualValues(t, 4, item["page"])
	done := lastFrame(t, frames, "done")
	assert.Equal(t, true, done["grounded"])
	assert.Equal(t, false, done["not_from_sources"])
	assert.Equal(t, "sources_web_checked", done["answer_basis"])
	assert.Equal(t, true, done["web_checked"])
	assert.Equal(t, false, done["from_web"])
	assert.Equal(t, false, done["web_unavailable"])
	assert.Empty(t, lastFrame(t, frames, "citations")["web_items"].([]any),
		"provider cited no [Wn], so no web citations are emitted")
	assert.Equal(t, "fake-1", done["model"])
	assert.Equal(t, aliceConn, done["connection_id"])
	assert.EqualValues(t, 11, done["tokens_in"])
	assert.EqualValues(t, 7, done["tokens_out"])
	assert.NotEmpty(t, done["message_id"])

	_, lastReq, _ := fake.snapshot()
	assert.Contains(t, lastReq.System, "Answer primarily using the numbered sources")
	assert.Contains(t, lastReq.System, "cross-check correctness")
	assert.Contains(t, lastReq.System, "flag the conflict explicitly")
	assert.Contains(t, lastReq.System, "[W1] (Mitochondrion - Wikipedia)")
	assert.Equal(t, []string{"What do mitochondria do?"}, searcher.snapshotQueries(),
		"only the question text is sent to web search")
	assert.Contains(t, lastReq.System, "Explain like a tutor.")
	assert.Contains(t, lastReq.System, "Write in French")
	assert.Contains(t, lastReq.System, "Cells paper")
	assert.NotContains(t, lastReq.System, "Plants paper", "unselected source must not reach the prompt")
	assert.NotContains(t, lastReq.System, "Photosynthesis")
	assert.Contains(t, lastReq.System, "[1] (Cells paper)\nSelected passage (the user is asking about this passage):\nselected ATP passage")
	assert.Less(t, strings.Index(lastReq.System, "selected ATP passage"),
		strings.Index(lastReq.System, "[2] (Cells paper"), "selection [1] leads the context, chunk hit is [2]")

	// Persistence + title + events.
	code, body = alice.do(http.MethodGet, messagesPath, "")
	require.Equal(t, http.StatusOK, code, string(body))
	var msgList struct {
		Items []struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			Model     string `json:"model"`
			TokensIn  int32  `json:"tokens_in"`
			Citations struct {
				Items []struct {
					ChunkID string `json:"chunk_id"`
				} `json:"items"`
			} `json:"citations"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(body, &msgList))
	require.Len(t, msgList.Items, 2)
	assert.Equal(t, "user", msgList.Items[0].Role)
	assert.Equal(t, "assistant", msgList.Items[1].Role)
	assert.NotContains(t, msgList.Items[1].Content, "[7]", "invalid marker stripped from stored answer")
	require.Len(t, msgList.Items[1].Citations.Items, 1)
	assert.Equal(t, cellsChunk.ID.String(), msgList.Items[1].Citations.Items[0].ChunkID)
	assert.Equal(t, "fake-1", msgList.Items[1].Model)
	assert.EqualValues(t, 11, msgList.Items[1].TokensIn)

	code, body = alice.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/chats", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "What do mitochondria do?", "title derived from first message")

	aliceUser, err := q.GetUserByEmail(ctx, "alice@example.com")
	require.NoError(t, err)
	events, err := q.ListEventsByNotebook(ctx, db.ListEventsByNotebookParams{
		NotebookID: notebookID, Limit: 50,
	})
	require.NoError(t, err)
	eventTypes := map[string]bool{}
	for _, e := range events {
		if e.UserID == aliceUser.ID {
			eventTypes[e.Type] = true
		}
	}
	assert.True(t, eventTypes["chat_message_sent"])
	assert.True(t, eventTypes["chat_answered"])

	// --- MRU connection beats a newer never-used one. ---
	// No selection on this turn, so the chunk hit is [1] again.
	fake.set("Mitochondria produce ATP [1].", nil, false)
	_ = connect(alice, "fake-3")
	code, body = alice.do(http.MethodPost, messagesPath, `{"content":"mitochondria ATP again?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Equal(t, "fake-1", lastFrame(t, parseSSE(t, body), "done")["model"],
		"most-recently-used connection wins over most recently created")

	// --- No default model: 422 before streaming, nothing persisted. ---
	noModelConn := connect(alice, "")
	before, err := q.ListMessagesByChat(ctx, mustUUID(t, chatID))
	require.NoError(t, err)
	code, body = alice.do(http.MethodPost, messagesPath,
		fmt.Sprintf(`{"content":"mitochondria?","connection_id":%q}`, noModelConn))
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_model")
	after, err := q.ListMessagesByChat(ctx, mustUUID(t, chatID))
	require.NoError(t, err)
	assert.Len(t, after, len(before), "422 persists nothing")

	// --- Provider error: SSE error event, user kept, assistant not. ---
	fake.set("", &providers.ProviderError{Code: providers.ErrRateLimited, Message: "slow down"}, false)
	code, body = alice.do(http.MethodPost, messagesPath, `{"content":"mitochondria ATP?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	errFrame := lastFrame(t, parseSSE(t, body), "error")
	assert.Equal(t, "rate_limited", errFrame["code"])
	assert.Contains(t, errFrame["message"], "rate limited")
	after, err = q.ListMessagesByChat(ctx, mustUUID(t, chatID))
	require.NoError(t, err)
	assert.Len(t, after, len(before)+1, "only the user message persists on provider error")
	fake.set("Mitochondria produce ATP [1].", nil, false)

	// --- Permissions: recipient can chat (own connection); stranger 404. ---
	bobUser, err := q.GetUserByEmail(ctx, "bob@example.com")
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: notebookID, UserID: bobUser.ID, Role: "recipient", AddedBy: aliceUser.ID,
	})
	require.NoError(t, err)
	bobChat := createChat(bob, nb.ID)
	// Bob has no connection yet: 422 no_connection, nothing persisted.
	code, body = bob.do(http.MethodPost, "/api/v1/chats/"+bobChat+"/messages",
		`{"content":"mitochondria ATP?"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_connection")
	bobMsgs, err := q.ListMessagesByChat(ctx, mustUUID(t, bobChat))
	require.NoError(t, err)
	assert.Empty(t, bobMsgs)
	// Alice's chats are invisible to bob (per-user), and vice versa.
	code, body = bob.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/chats", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.NotContains(t, string(body), chatID)
	code, _ = bob.do(http.MethodGet, messagesPath, "")
	assert.Equal(t, http.StatusNotFound, code)
	// Recipient with a connection chats fine, on his own connection.
	_ = connect(bob, "fake-1")
	code, body = bob.do(http.MethodPost, "/api/v1/chats/"+bobChat+"/messages",
		`{"content":"mitochondria ATP?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Equal(t, true, lastFrame(t, parseSSE(t, body), "done")["grounded"])

	// Carol has no access at all.
	code, _ = carol.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/chats", "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = carol.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/chats", `{}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = carol.do(http.MethodPost, messagesPath, `{"content":"mitochondria?"}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = carol.do(http.MethodDelete, "/api/v1/chats/"+chatID, "")
	assert.Equal(t, http.StatusNotFound, code)

	// --- Zero sources: labelled from-web answer. ---
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Empty"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var emptyNB struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &emptyNB))
	emptyChat := createChat(alice, emptyNB.ID)
	searcher.set([]websearch.Result{
		{N: 1, Title: "Gravity - Wikipedia", URL: "https://en.wikipedia.org/wiki/Gravity", Snippet: "Gravity attracts masses."},
	}, nil)
	fake.set("Gravity pulls masses together [W1].", nil, false)
	code, body = alice.do(http.MethodPost, "/api/v1/chats/"+emptyChat+"/messages",
		`{"content":"What is gravity?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	frames = parseSSE(t, body)
	done = lastFrame(t, frames, "done")
	assert.Equal(t, true, done["not_from_sources"])
	assert.Equal(t, false, done["grounded"])
	assert.Equal(t, "from_web", done["answer_basis"])
	assert.Equal(t, true, done["from_web"])
	assert.Empty(t, lastFrame(t, frames, "citations")["items"].([]any))
	webItems := lastFrame(t, frames, "citations")["web_items"].([]any)
	require.Len(t, webItems, 1)
	assert.Equal(t, "Gravity - Wikipedia", webItems[0].(map[string]any)["title"])
	assert.Equal(t, "https://en.wikipedia.org/wiki/Gravity", webItems[0].(map[string]any)["url"])
	_, lastReq, _ = fake.snapshot()
	assert.Contains(t, lastReq.System, "from the web — not from your sources")
	// Basis + web citations persist for reload labelling.
	code, body = alice.do(http.MethodGet, "/api/v1/chats/"+emptyChat+"/messages", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"answer_basis":"from_web"`)
	assert.Contains(t, string(body), "Gravity - Wikipedia")

	// Selection-only grounding: a selected passage grounds the answer
	// even in a notebook with zero sources, and skips web search.
	queriesBefore := len(searcher.snapshotQueries())
	fake.set("That passage is about ATP.", nil, false)
	code, body = alice.do(http.MethodPost, "/api/v1/chats/"+emptyChat+"/messages",
		`{"content":"Explain this passage","selection":{"text":"Mitochondria produce ATP."}}`)
	require.Equal(t, http.StatusOK, code, string(body))
	done = lastFrame(t, parseSSE(t, body), "done")
	assert.Equal(t, true, done["grounded"])
	assert.Equal(t, false, done["not_from_sources"])
	assert.Equal(t, "sources", done["answer_basis"])
	assert.Len(t, searcher.snapshotQueries(), queriesBefore,
		"selection-only turns do not web-search")
	_, lastReq, _ = fake.snapshot()
	assert.Contains(t, lastReq.System, "Mitochondria produce ATP.")

	// --- Below threshold: answered from the web, not flat-refused. ---
	// The only selected source is Plants (basis 1); the basis-0 query
	// embedding is orthogonal (cosine sim 0 < 0.02) and the query terms
	// match nothing full-text.
	plantsChat := createChat(alice, nb.ID)
	plantsSrc, err := q.ListSourcesByNotebook(ctx, notebookID)
	require.NoError(t, err)
	var plantsID string
	for _, src := range plantsSrc {
		if src.Title == "Plants paper" {
			plantsID = src.ID.String()
		}
	}
	require.NotEmpty(t, plantsID)
	searcher.set([]websearch.Result{
		{N: 1, Title: "Zebra - Wikipedia", URL: "https://en.wikipedia.org/wiki/Zebra", Snippet: "Zebras are striped equines."},
	}, nil)
	fake.set("Zebras are striped equines [W1].", nil, false)
	code, body = alice.do(http.MethodPost, "/api/v1/chats/"+plantsChat+"/messages",
		fmt.Sprintf(`{"content":"zebra xylophone quantum","source_ids":[%q]}`, plantsID))
	require.Equal(t, http.StatusOK, code, string(body))
	frames = parseSSE(t, body)
	assert.Contains(t, sseText(frames), "Zebras are striped")
	assert.NotContains(t, sseText(frames), "don't cover this")
	done = lastFrame(t, frames, "done")
	assert.Equal(t, false, done["grounded"])
	assert.Equal(t, true, done["not_from_sources"])
	assert.Equal(t, "from_web", done["answer_basis"])
	assert.Empty(t, lastFrame(t, frames, "citations")["items"].([]any))
	require.Len(t, lastFrame(t, frames, "citations")["web_items"].([]any), 1)
	_, lastReq, _ = fake.snapshot()
	assert.Contains(t, lastReq.System, "selected sources do not cover this question")

	// --- Web-checked grounded answer cites both [n] and [Wn]. ---
	searcher.set(mitoWebResults, nil)
	fake.set("Mitochondria produce ATP [1], confirmed by the web [W1].", nil, false)
	code, body = alice.do(http.MethodPost, messagesPath, `{"content":"mitochondria ATP?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	frames = parseSSE(t, body)
	done = lastFrame(t, frames, "done")
	assert.Equal(t, "sources_web_checked", done["answer_basis"])
	require.Len(t, lastFrame(t, frames, "citations")["items"].([]any), 1)
	webItems = lastFrame(t, frames, "citations")["web_items"].([]any)
	require.Len(t, webItems, 1)
	assert.Equal(t, "Mitochondrion - Wikipedia", webItems[0].(map[string]any)["title"])

	// --- Search failure degrades honestly, never fabricates. ---
	// Grounded: sources-only answer still works, web_unavailable set.
	searcher.set(nil, fmt.Errorf("search down"))
	fake.set("Mitochondria produce ATP [1].", nil, false)
	code, body = alice.do(http.MethodPost, messagesPath, `{"content":"mitochondria ATP?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	frames = parseSSE(t, body)
	done = lastFrame(t, frames, "done")
	assert.Equal(t, "sources", done["answer_basis"])
	assert.Equal(t, true, done["web_unavailable"])
	assert.Empty(t, lastFrame(t, frames, "citations")["web_items"].([]any))
	_, lastReq, _ = fake.snapshot()
	assert.Contains(t, lastReq.System, "Answer using ONLY the numbered sources")
	// No-source: general knowledge, labelled unverified, no [Wn].
	fake.set("Zebras are striped equines.", nil, false)
	code, body = alice.do(http.MethodPost, "/api/v1/chats/"+plantsChat+"/messages",
		fmt.Sprintf(`{"content":"zebra xylophone quantum","source_ids":[%q]}`, plantsID))
	require.Equal(t, http.StatusOK, code, string(body))
	frames = parseSSE(t, body)
	done = lastFrame(t, frames, "done")
	assert.Equal(t, "general", done["answer_basis"])
	assert.Equal(t, true, done["web_unavailable"])
	assert.Equal(t, true, done["not_from_sources"])
	assert.Empty(t, lastFrame(t, frames, "citations")["web_items"].([]any))
	_, lastReq, _ = fake.snapshot()
	assert.Contains(t, lastReq.System, "general knowledge, unverified")

	// --- Web cross-reference disabled: deterministic refusal returns. ---
	disabledOpts := opts
	disabledOpts.WebCrossReference = false
	disabledOpts.WebSearcher = nil
	aliceNoWeb := &client{t: t, router: httpapi.NewRouter(disabledOpts), cookie: alice.cookie}
	callsBefore, _, _ := fake.snapshot()
	code, body = aliceNoWeb.do(http.MethodPost, "/api/v1/chats/"+plantsChat+"/messages",
		fmt.Sprintf(`{"content":"zebra xylophone quantum","source_ids":[%q]}`, plantsID))
	require.Equal(t, http.StatusOK, code, string(body))
	frames = parseSSE(t, body)
	assert.Contains(t, sseText(frames), "don't cover this")
	done = lastFrame(t, frames, "done")
	assert.Equal(t, false, done["grounded"])
	assert.Equal(t, false, done["not_from_sources"])
	assert.Equal(t, "sources_dont_cover", done["answer_basis"])
	assert.Empty(t, lastFrame(t, frames, "citations")["items"].([]any))
	callsAfter, _, _ := fake.snapshot()
	assert.Equal(t, callsBefore, callsAfter, "refusal must not call the provider")
	searcher.set(mitoWebResults, nil)

	// --- On-device client endpoint. ---
	clientChat := createChat(alice, nb.ID)
	clientPath := "/api/v1/chats/" + clientChat + "/messages/client"
	code, body = alice.do(http.MethodPost, clientPath, fmt.Sprintf(
		`{"user_content":"mitochondria?","assistant_content":"They make ATP [1].","model":"on-device-1","citations":[{"n":1,"chunk_id":%q}]}`,
		cellsChunk.ID.String()))
	require.Equal(t, http.StatusCreated, code, string(body))
	assert.Contains(t, string(body), "Cells paper", "citation fields filled from DB")
	assert.Contains(t, string(body), "on-device-1")
	// Invalid citation (chunk from another notebook / unknown): 400,
	// nothing persisted.
	code, body = alice.do(http.MethodPost, clientPath,
		`{"user_content":"q","assistant_content":"a [1]","citations":[{"n":1,"chunk_id":"123e4567-e89b-12d3-a456-426614174000"}]}`)
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	// Source mismatch: 400.
	code, _ = alice.do(http.MethodPost, clientPath, fmt.Sprintf(
		`{"user_content":"q","assistant_content":"a [1]","citations":[{"n":1,"chunk_id":%q,"source_id":%q}]}`,
		cellsChunk.ID.String(), plantsID))
	assert.Equal(t, http.StatusBadRequest, code)
	clientMsgs, err := q.ListMessagesByChat(ctx, mustUUID(t, clientChat))
	require.NoError(t, err)
	assert.Len(t, clientMsgs, 2, "rejected client exchanges persist nothing")

	// --- Cancellation reaches the provider. ---
	fake.set("streaming answer tokens here", nil, true)
	server := httptest.NewServer(router)
	defer server.Close()
	reqCtx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		server.URL+messagesPath, strings.NewReader(`{"content":"mitochondria ATP?"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pagr-CSRF", "1")
	req.AddCookie(&http.Cookie{Name: "pagr_session", Value: alice.cookie})
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	reader := bufio.NewReader(resp.Body)
	_, err = reader.ReadString('\n') // first SSE line arrived: streaming live
	require.NoError(t, err)
	cancel()
	_ = resp.Body.Close()
	require.Eventually(t, func() bool {
		_, _, cancelled := fake.snapshot()
		return cancelled
	}, 5*time.Second, 50*time.Millisecond, "provider call must observe client cancellation")
	fake.set("Mitochondria produce ATP [1].", nil, false)

	// --- Delete own chat. ---
	code, _ = alice.do(http.MethodDelete, "/api/v1/chats/"+clientChat, "")
	assert.Equal(t, http.StatusNoContent, code)
	code, _ = alice.do(http.MethodGet, "/api/v1/chats/"+clientChat+"/messages", "")
	assert.Equal(t, http.StatusNotFound, code)
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id := pgtype.UUID{Valid: true}
	require.NoError(t, id.Scan(s))
	return id
}
