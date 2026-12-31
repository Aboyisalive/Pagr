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
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/websearch"
)

// Phase 9 (chunk 1): notebook highlights list is personal-only with
// source_title, and a selection with anchor is accepted, persisted on
// the user message, and answered against as citation [1] (web check
// skipped for the selection-only turn). Invalid anchors and foreign
// selection sources are 400s that persist nothing.
func TestIntegrationPhase9Highlighting(t *testing.T) {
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

	fake := &fakeChatProvider{response: "The passage [1] explains ATP."}
	searcher := &fakeWebSearcher{results: mitoWebResults}
	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 3)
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
		Embedder:   basisEmbedder{},
		ProviderFactory: func(providers.Config) (providers.Provider, error) {
			return fake, nil
		},
		WebCrossReference: true,
		WebSearcher:       searcher,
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
	aliceID := signup(alice, "alice9@example.com")
	bobID := signup(bob, "bob9@example.com")
	aliceUUID := pgtype.UUID{Valid: true}
	require.NoError(t, aliceUUID.Scan(aliceID))
	bobUUID := pgtype.UUID{Valid: true}
	require.NoError(t, bobUUID.Scan(bobID))

	createNotebook := func(title string) (string, pgtype.UUID) {
		code, body := alice.do(http.MethodPost, "/api/v1/notebooks",
			fmt.Sprintf(`{"title":%q}`, title))
		require.Equal(t, http.StatusCreated, code, string(body))
		var nb struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &nb))
		id := pgtype.UUID{Valid: true}
		require.NoError(t, id.Scan(nb.ID))
		return nb.ID, id
	}
	nbID, notebookID := createNotebook("Highlights notebook")
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: notebookID, UserID: bobUUID, Role: "recipient", AddedBy: aliceUUID,
	})
	require.NoError(t, err)

	seedSource := func(nb pgtype.UUID, title, status string) db.Source {
		src, err := q.CreateSource(ctx, db.CreateSourceParams{
			NotebookID: nb, Type: "text", Title: title, Status: status,
			KeyTopics: []byte(`[]`), CreatedBy: aliceUUID,
		})
		require.NoError(t, err)
		return src
	}
	cellsSrc := seedSource(notebookID, "Cells paper", "ready")
	plantsSrc := seedSource(notebookID, "Plants paper", "ready")

	createHighlight := func(sourceID, body string) {
		code, resp := alice.do(http.MethodPost,
			"/api/v1/sources/"+sourceID+"/highlights", body)
		require.Equal(t, http.StatusCreated, code, string(resp))
	}
	createHighlight(cellsSrc.ID.String(),
		`{"color":"crimson","anchor":{"quote":"Mitochondria","prefix":"","suffix":" produce","page":1,"start":0,"end":12}}`)
	createHighlight(plantsSrc.ID.String(),
		`{"color":"amber","anchor":{"quote":"Photosynthesis","prefix":"","suffix":" converts","page":2,"start":0,"end":14}}`)

	// Notebook highlights: alice sees both (with source_title);
	// bob (recipient, same notebook) sees none of alice's.
	type highlightItem struct {
		ID          string  `json:"id"`
		SourceID    string  `json:"source_id"`
		SourceTitle *string `json:"source_title"`
		Color       string  `json:"color"`
	}
	listNotebookHighlights := func(c *client, notebook string) ([]highlightItem, []byte) {
		code, body := c.do(http.MethodGet,
			"/api/v1/notebooks/"+notebook+"/highlights", "")
		require.Equal(t, http.StatusOK, code, string(body))
		var list struct {
			Items []highlightItem `json:"items"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		return list.Items, body
	}
	items, raw := listNotebookHighlights(alice, nbID)
	require.Len(t, items, 2)
	assert.Contains(t, string(raw), `"source_title"`)
	titles := []string{}
	for _, item := range items {
		require.NotNil(t, item.SourceTitle, "source_title must be populated")
		titles = append(titles, *item.SourceTitle)
	}
	assert.ElementsMatch(t, []string{"Cells paper", "Plants paper"}, titles)
	// Newest first (created_at DESC): the plants highlight is newer.
	assert.Equal(t, "Plants paper", *items[0].SourceTitle)
	bobItems, _ := listNotebookHighlights(bob, nbID)
	assert.Empty(t, bobItems, "highlights are personal: bob sees none of alice's")

	// Selection notebook: source exists but is not ready, so a turn
	// grounded only by the selection is selection-only.
	selNBID, selNotebookID := createNotebook("Selection notebook")
	selSrc := seedSource(selNotebookID, "Selection paper", "queued")

	code, body := alice.do(http.MethodPost, "/api/v1/connections",
		`{"kind":"api_key","api_key":"sk-test-1234","default_model":"fake-1"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	code, body = alice.do(http.MethodPost,
		"/api/v1/notebooks/"+selNBID+"/chats", `{}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var chatRow struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &chatRow))
	messagesPath := "/api/v1/chats/" + chatRow.ID + "/messages"

	anchorJSON := `{"quote":"Mitochondria produce ATP.","prefix":"","suffix":"","page":4,"start":0,"end":25}`
	// Invalid anchor (end < start): 400, nothing persisted.
	code, body = alice.do(http.MethodPost, messagesPath, fmt.Sprintf(
		`{"content":"Explain this","selection":{"text":"Mitochondria produce ATP.","source_id":%q,"anchor":{"quote":"Mitochondria produce ATP.","prefix":"","suffix":"","page":4,"start":10,"end":5}}}`,
		selSrc.ID.String()))
	assert.Equal(t, http.StatusBadRequest, code, string(body))

	// Foreign source (belongs to the other notebook): 400, and the
	// foreign source's title never leaks into the problem.
	code, body = alice.do(http.MethodPost, messagesPath, fmt.Sprintf(
		`{"content":"Explain this","selection":{"text":"Mitochondria produce ATP.","source_id":%q,"anchor":%s}}`,
		cellsSrc.ID.String(), anchorJSON))
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	assert.Contains(t, string(body), "selection source is not in this notebook")
	assert.NotContains(t, string(body), "Cells paper")

	// Retrieve validates anchors and foreign sources the same way.
	retrievePath := "/api/v1/notebooks/" + selNBID + "/retrieve"
	code, _ = alice.do(http.MethodPost, retrievePath, fmt.Sprintf(
		`{"query":"mitochondria","selection":{"text":"Mitochondria produce ATP.","source_id":%q,"anchor":{"quote":"x","page":1,"start":5,"end":2}}}`,
		selSrc.ID.String()))
	assert.Equal(t, http.StatusBadRequest, code)
	code, body = alice.do(http.MethodPost, retrievePath, fmt.Sprintf(
		`{"query":"mitochondria","selection":{"text":"Mitochondria produce ATP.","source_id":%q,"anchor":%s}}`,
		cellsSrc.ID.String(), anchorJSON))
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	assert.NotContains(t, string(body), "Cells paper")

	// Nothing persisted by the rejected turns.
	code, body = alice.do(http.MethodGet, messagesPath, "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"items":[]`)

	// Valid selection+anchor: accepted, answered against as
	// citation [1], web check skipped, selection persisted.
	searcher.set([]websearch.Result{mitoWebResults[0]}, nil)
	code, body = alice.do(http.MethodPost, messagesPath, fmt.Sprintf(
		`{"content":"Explain this passage","selection":{"text":"Mitochondria produce ATP.","source_id":%q,"anchor":%s}}`,
		selSrc.ID.String(), anchorJSON))
	require.Equal(t, http.StatusOK, code, string(body))
	frames := parseSSE(t, body)
	citationItems := lastFrame(t, frames, "citations")["items"].([]any)
	require.Len(t, citationItems, 1, "the [1] marker resolves to the selection citation")
	item := citationItems[0].(map[string]any)
	assert.EqualValues(t, 1, item["n"])
	assert.Equal(t, "00000000-0000-0000-0000-000000000000", item["chunk_id"])
	assert.Equal(t, selSrc.ID.String(), item["source_id"])
	assert.Equal(t, "Selection paper", item["source_title"])
	assert.EqualValues(t, 4, item["page"])
	assert.Equal(t, "Mitochondria produce ATP.", item["quote"])
	assert.EqualValues(t, 0, item["char_start"])
	assert.EqualValues(t, 25, item["char_end"])
	done := lastFrame(t, frames, "done")
	assert.Equal(t, true, done["grounded"])
	assert.Equal(t, false, done["not_from_sources"])
	assert.Equal(t, "sources", done["answer_basis"])
	assert.Empty(t, searcher.snapshotQueries(),
		"selection-only turns skip the web check even with citation [1]")

	_, lastReq, _ := fake.snapshot()
	assert.Contains(t, lastReq.System, "[1] (Selection paper, page 4)")
	assert.Contains(t, lastReq.System, "Selected passage (the user is asking about this passage)")
	assert.Contains(t, lastReq.System, "Cite every claim with its source number")
	assert.NotContains(t, lastReq.System, "There are no numbered sources")

	// Persisted on the user message (text, source_id, anchor).
	code, body = alice.do(http.MethodGet, messagesPath, "")
	require.Equal(t, http.StatusOK, code, string(body))
	var msgList struct {
		Items []struct {
			Role      string `json:"role"`
			Selection *struct {
				Text     *string `json:"text"`
				SourceID *string `json:"source_id"`
				Anchor   *struct {
					Quote string `json:"quote"`
					Page  int32  `json:"page"`
					Start *int32 `json:"start"`
					End   *int32 `json:"end"`
				} `json:"anchor"`
			} `json:"selection"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(body, &msgList))
	require.Len(t, msgList.Items, 2)
	require.NotNil(t, msgList.Items[0].Selection)
	require.NotNil(t, msgList.Items[0].Selection.Text)
	assert.Equal(t, "Mitochondria produce ATP.", *msgList.Items[0].Selection.Text)
	require.NotNil(t, msgList.Items[0].Selection.SourceID)
	assert.Equal(t, selSrc.ID.String(), *msgList.Items[0].Selection.SourceID)
	require.NotNil(t, msgList.Items[0].Selection.Anchor)
	anchor := msgList.Items[0].Selection.Anchor
	assert.Equal(t, "Mitochondria produce ATP.", anchor.Quote)
	assert.Equal(t, int32(4), anchor.Page)
	require.NotNil(t, anchor.Start)
	assert.Equal(t, int32(0), *anchor.Start)
	require.NotNil(t, anchor.End)
	assert.Equal(t, int32(25), *anchor.End)
}
