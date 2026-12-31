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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// recordingProvider answers generation with schema-valid cited
// Markdown per kind and records every system/user prompt, so tests
// can assert language and focus reached the provider.
type recordingProvider struct {
	providers.MockProvider
	mu      sync.Mutex
	systems []string
	users   []string
	fail    bool
}

func (p *recordingProvider) record(req providers.ChatRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.systems = append(p.systems, req.System)
	if len(req.Messages) > 0 {
		p.users = append(p.users, req.Messages[len(req.Messages)-1].Content)
	}
}

func (p *recordingProvider) Complete(_ context.Context, req providers.ChatRequest) (*providers.Completion, error) {
	p.record(req)
	p.mu.Lock()
	fail := p.fail
	p.mu.Unlock()
	if fail {
		return nil, errors.New("provider exploded")
	}
	user := req.Messages[len(req.Messages)-1].Content
	var body string
	switch {
	case strings.Contains(user, "write a study guide"):
		body = "## Key concepts\nATP is energy currency [1]; chlorophyll captures light [2].\n" +
			"## Glossary\nATP: energy currency [1]. Chlorophyll: light pigment [2].\n" +
			"## Review questions\nHow do cells make ATP?\nWhat does chlorophyll absorb?\n" +
			"## Things to revisit\nEnergy flow between the two sources [1][2]."
	case strings.Contains(user, "write a faq"):
		var b strings.Builder
		for i := 0; i < 8; i++ {
			fmt.Fprintf(&b, "## Question %d about energy?\nCells make ATP [1] and plants capture light [2].\n", i+1)
		}
		body = b.String()
	case strings.Contains(user, "write a briefing"):
		body = "# Energy briefing\n## Executive summary\nCells and plants move energy [1][2].\n" +
			"## Key points\n- Mitochondria produce ATP [1].\n- Chlorophyll absorbs light [2].\n" +
			"## Open questions\nHow efficient is the transfer [1]?"
	default: // summary
		body = "## Overview\nCells convert energy [1] and plants capture light [2]. " +
			"This overview keeps going with enough words to pass the schema check for a summary output body.\n\n" +
			"## Key ideas\nMitochondria produce ATP [1]. Chlorophyll absorbs light [2]. " +
			"Both processes move energy through living systems in ways students must explain clearly.\n\n" +
			"## Conclusion\nEnergy flow links the two sources together [1][2]. Bogus [9]."
	}
	return &providers.Completion{Text: body, Model: "mock-1"}, nil
}

func (p *recordingProvider) Chat(ctx context.Context, req providers.ChatRequest) (<-chan providers.StreamEvent, error) {
	p.record(req)
	out := make(chan providers.StreamEvent, 2)
	out <- providers.StreamEvent{Text: "Answer from general knowledge."}
	out <- providers.StreamEvent{Done: true, Usage: providers.Usage{InputTokens: 3, OutputTokens: 4}}
	close(out)
	return out, nil
}

type outputView struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Language string `json:"language"`
	Focus    string `json:"focus"`
	Error    string `json:"error"`
	Version  int    `json:"version"`
	Status   string `json:"status"`
	Payload  struct {
		Body      string `json:"body"`
		Citations []any  `json:"citations"`
	} `json:"payload"`
	SourceIDs []string `json:"source_ids"`
}

// Phase 10 acceptance: from a notebook with two sources, generate
// each of the four kinds in two languages; all saved and viewable.
// Plus queued/failed/retry, permissions, notebook-default language,
// focus, selected sources, and chat language override.
func TestIntegrationPhase10(t *testing.T) {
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
	blobs, err := blobstore.NewLocal(t.TempDir())
	require.NoError(t, err)

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 11)
	}
	recorder := &recordingProvider{}
	factory := func(providers.Config) (providers.Provider, error) { return recorder, nil }
	enq := &fakeEnqueuer{}
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL:      time.Hour,
		MasterKey:       masterKey,
		Blobs:           blobs,
		Enqueuer:        enq,
		ProviderFactory: factory,
		RateLimits:      httpapi.RateLimitConfig{GenerationLimit: 100},
	})
	ring, err := providers.NewSingleKeyCipher(masterKey)
	require.NoError(t, err)
	genSvc := &outputs.Service{
		Store:       q,
		Connections: providers.NewConnectionService(q, ring, providers.ConnectionOptions{ProviderFactory: factory}),
	}
	runQueued := func(from int) {
		t.Helper()
		for _, args := range enq.generated[from:] {
			require.NoError(t, genSvc.Run(ctx, args, 1, 3), "run %+v", args)
		}
	}

	alice := &client{t: t, router: router} // owner
	bob := &client{t: t, router: router}   // recipient
	dave := &client{t: t, router: router}  // member
	signup := func(c *client, email string) pgtype.UUID {
		code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
			fmt.Sprintf(`{"email":%q,"password":"not-a-real-password-test-fixture"}`, email))
		require.Equal(t, http.StatusCreated, code, string(body))
		var u struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		require.NoError(t, json.Unmarshal(body, &u))
		id := pgtype.UUID{Valid: true}
		require.NoError(t, id.Scan(u.User.ID))
		return id
	}
	aliceID := signup(alice, "alice10@example.com")
	bobID := signup(bob, "bob10@example.com")
	daveID := signup(dave, "dave10@example.com")

	// Notebook default language: name normalizes to code, junk 400s.
	code, body := alice.do(http.MethodPost, "/api/v1/notebooks",
		`{"title":"Bad","output_language":"klingon"}`)
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks",
		`{"title":"Bio","output_language":"Yoruba"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID             string `json:"id"`
		OutputLanguage string `json:"output_language"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	assert.Equal(t, "yo", nb.OutputLanguage)
	notebookID := pgtype.UUID{Valid: true}
	require.NoError(t, notebookID.Scan(nb.ID))
	for userID, role := range map[pgtype.UUID]string{bobID: "recipient", daveID: "member"} {
		_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
			NotebookID: notebookID, UserID: userID, Role: role, AddedBy: aliceID,
		})
		require.NoError(t, err)
	}

	mkSource := func(title, text string) db.Source {
		src, err := q.CreateSource(ctx, db.CreateSourceParams{
			NotebookID: notebookID, Type: "text", Title: title,
			Status: "ready", KeyTopics: []byte(`[]`), CreatedBy: aliceID,
		})
		require.NoError(t, err)
		_, err = q.CreateChunk(ctx, db.CreateChunkParams{
			SourceID: src.ID, Position: 0, Text: text,
			CharStart: 0, CharEnd: int32(len(text)),
		})
		require.NoError(t, err)
		return src
	}
	cells := mkSource("Cells", "Mitochondria produce ATP in cells.")
	plants := mkSource("Plants", "Chlorophyll absorbs light in plants.")
	_ = plants

	listOutputs := func(c *client) []outputView {
		code, body := c.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/outputs", "")
		require.Equal(t, http.StatusOK, code, string(body))
		var list struct {
			Items []outputView `json:"items"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		return list.Items
	}

	// No connection -> 422, nothing persisted. Then no model -> 422.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_connection")
	assert.Empty(t, listOutputs(alice))
	code, body = alice.do(http.MethodPost, "/api/v1/connections",
		`{"kind":"api_key","api_key":"sk-test-1234"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var conn struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &conn))
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_model")
	assert.Empty(t, listOutputs(alice))
	code, _ = alice.do(http.MethodPatch, "/api/v1/connections/"+conn.ID, `{"default_model":"mock-1"}`)
	require.Equal(t, http.StatusOK, code)

	// Invalid language / overlong focus are 400s before enqueue.
	code, _ = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"summary","language":"klingon"}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		fmt.Sprintf(`{"kind":"summary","focus":%q}`, strings.Repeat("x", 501)))
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Empty(t, listOutputs(alice))

	// Acceptance: 4 kinds x 2 languages, queued then run by worker.
	from := len(enq.generated)
	for _, lang := range []string{"en", "fr"} {
		for _, kind := range []string{"summary", "study_guide", "faq", "briefing"} {
			code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
				fmt.Sprintf(`{"kind":%q,"language":%q}`, kind, lang))
			require.Equal(t, http.StatusAccepted, code, string(body))
			var out outputView
			require.NoError(t, json.Unmarshal(body, &out))
			assert.Equal(t, "queued", out.Status)
			assert.Equal(t, lang, out.Language)
			assert.Empty(t, out.Payload.Body)
		}
	}
	require.Len(t, enq.generated, from+8)
	runQueued(from)
	items := listOutputs(alice)
	require.Len(t, items, 8, "multiple outputs coexist")
	byKindLang := map[string]int{}
	for _, item := range items {
		assert.Equal(t, "ready", item.Status, item.Kind)
		assert.Contains(t, item.Payload.Body, "[1]")
		assert.NotContains(t, item.Payload.Body, "[9]", "invalid markers stripped")
		assert.NotEmpty(t, item.Payload.Citations)
		assert.Len(t, item.SourceIDs, 2, "default: all ready sources")
		byKindLang[item.Kind+"/"+item.Language]++
	}
	for _, lang := range []string{"en", "fr"} {
		for _, kind := range []string{"summary", "study_guide", "faq", "briefing"} {
			assert.Equal(t, 1, byKindLang[kind+"/"+lang], kind+"/"+lang)
		}
	}
	recorder.mu.Lock()
	systems := strings.Join(recorder.systems, "\n")
	recorder.mu.Unlock()
	assert.Contains(t, systems, "Write in English. Keep citation markers unchanged.")
	assert.Contains(t, systems, "Write in French. Keep citation markers unchanged.")
	events, err := q.ListEventsByNotebook(ctx, db.ListEventsByNotebookParams{
		NotebookID: notebookID, Limit: 100,
	})
	require.NoError(t, err)
	generated := 0
	for _, e := range events {
		if e.Type == "output_generated" {
			generated++
		}
	}
	assert.Equal(t, 8, generated, "output_generated per generation")

	// Notebook-default language (yo) + focus reach the prompt/row.
	from = len(enq.generated)
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"faq","focus":"exam traps"}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	var focused outputView
	require.NoError(t, json.Unmarshal(body, &focused))
	assert.Equal(t, "yo", focused.Language, "notebook default language")
	assert.Equal(t, "exam traps", focused.Focus)
	runQueued(from)
	recorder.mu.Lock()
	lastUser := recorder.users[len(recorder.users)-1]
	lastSystem := recorder.systems[len(recorder.systems)-1]
	recorder.mu.Unlock()
	assert.Contains(t, lastSystem, "Write in Yoruba")
	assert.Contains(t, lastUser, "Focus: exam traps")

	// Selected sources restrict context and are recorded.
	from = len(enq.generated)
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		fmt.Sprintf(`{"kind":"briefing","language":"en","source_ids":[%q]}`, cells.ID.String()))
	require.Equal(t, http.StatusAccepted, code, string(body))
	var selected outputView
	require.NoError(t, json.Unmarshal(body, &selected))
	assert.Equal(t, []string{cells.ID.String()}, selected.SourceIDs)
	runQueued(from)
	recorder.mu.Lock()
	lastUser = recorder.users[len(recorder.users)-1]
	recorder.mu.Unlock()
	assert.Contains(t, lastUser, "[1] Cells")
	assert.NotContains(t, lastUser, "Plants")

	// Recipient cannot generate; member can, on his own connection.
	code, _ = bob.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = dave.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code,
		"member without a connection: generation runs on the triggering user")
	code, body = dave.do(http.MethodPost, "/api/v1/connections",
		`{"kind":"api_key","api_key":"sk-test-5678","default_model":"mock-1"}`)
	if code != http.StatusCreated {
		// default_model may not be accepted on create; patch it then.
		require.Equal(t, http.StatusCreated, code, string(body))
	}
	var daveConn struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &daveConn))
	code, _ = dave.do(http.MethodPatch, "/api/v1/connections/"+daveConn.ID, `{"default_model":"mock-1"}`)
	require.Equal(t, http.StatusOK, code)
	from = len(enq.generated)
	code, body = dave.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"summary","language":"en"}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	runQueued(from)

	// Regenerate: new version linked by title+kind, original kept.
	var summary outputView
	maxSummaryVersion := 0
	for _, item := range listOutputs(alice) {
		if item.Kind == "summary" && item.Title == "Summary" {
			if item.Version > maxSummaryVersion {
				maxSummaryVersion = item.Version
			}
			if item.Language == "en" {
				summary = item
			}
		}
	}
	from = len(enq.generated)
	code, body = alice.do(http.MethodPost, "/api/v1/outputs/"+summary.ID+"/regenerate", `{}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	var regen outputView
	require.NoError(t, json.Unmarshal(body, &regen))
	assert.Equal(t, summary.Title, regen.Title)
	assert.Equal(t, summary.Kind, regen.Kind)
	assert.Equal(t, maxSummaryVersion+1, regen.Version)
	assert.NotEqual(t, summary.ID, regen.ID)
	runQueued(from)
	foundOriginal := false
	for _, item := range listOutputs(alice) {
		if item.ID == summary.ID && item.Status == "ready" {
			foundOriginal = true
		}
	}
	assert.True(t, foundOriginal, "original kept after regenerate")

	// Failure surfaces failed+error; retry re-queues the same row.
	recorder.mu.Lock()
	recorder.fail = true
	recorder.mu.Unlock()
	from = len(enq.generated)
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"briefing","title":"Retry me","language":"en"}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	var retryMe outputView
	require.NoError(t, json.Unmarshal(body, &retryMe))
	require.Len(t, enq.generated, from+1)
	err = genSvc.Run(ctx, enq.generated[from], 3, 3) // last attempt
	require.Error(t, err)
	for _, item := range listOutputs(alice) {
		if item.ID == retryMe.ID {
			assert.Equal(t, "failed", item.Status)
			assert.Contains(t, item.Error, "provider exploded")
		}
	}
	recorder.mu.Lock()
	recorder.fail = false
	recorder.mu.Unlock()
	from = len(enq.generated)
	code, body = alice.do(http.MethodPost, "/api/v1/outputs/"+retryMe.ID+"/retry", `{}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	require.NoError(t, json.Unmarshal(body, &retryMe))
	assert.Equal(t, "queued", retryMe.Status)
	assert.Empty(t, retryMe.Error)
	runQueued(from)
	for _, item := range listOutputs(alice) {
		if item.ID == retryMe.ID {
			assert.Equal(t, "ready", item.Status)
			assert.NotEmpty(t, item.Payload.Body)
		}
	}
	code, _ = alice.do(http.MethodPost, "/api/v1/outputs/"+retryMe.ID+"/retry", `{}`)
	assert.Equal(t, http.StatusConflict, code, "only failed outputs retry")

	// No ready sources -> 422 no_ready_sources, nothing persisted.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Empty"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var emptyNB struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &emptyNB))
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+emptyNB.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_ready_sources")

	// Chat language override reaches the prompt; junk 400s.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+emptyNB.ID+"/chats", `{}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var chatRow struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &chatRow))
	code, _ = alice.do(http.MethodPost, "/api/v1/chats/"+chatRow.ID+"/messages",
		`{"content":"hello","language":"klingon"}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, body = alice.do(http.MethodPost, "/api/v1/chats/"+chatRow.ID+"/messages",
		`{"content":"hello","language":"ha"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	recorder.mu.Lock()
	lastSystem = recorder.systems[len(recorder.systems)-1]
	recorder.mu.Unlock()
	assert.Contains(t, lastSystem, "Write in Hausa. Keep citation markers unchanged.")
}
