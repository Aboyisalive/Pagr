// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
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

// studyProvider answers structured generation and short-answer
// grading. The first flashcards call is invalid JSON on purpose, so
// the repair retry is exercised end to end.
type studyProvider struct {
	providers.MockProvider
	mu         sync.Mutex
	flashCalls int
}

func (p *studyProvider) Complete(_ context.Context, req providers.ChatRequest) (*providers.Completion, error) {
	user := req.Messages[len(req.Messages)-1].Content
	var body string
	switch {
	case strings.Contains(req.System, "You grade short quiz answers"):
		// Echo a verdict for every item_id in the payload.
		var questions []struct {
			ItemID string `json:"item_id"`
		}
		start := strings.Index(user, "[")
		require := json.Unmarshal([]byte(user[start:]), &questions)
		if require != nil {
			return nil, require
		}
		var grades strings.Builder
		grades.WriteString(`{"grades":[`)
		for i, q := range questions {
			if i > 0 {
				grades.WriteString(",")
			}
			fmt.Fprintf(&grades, `{"item_id":%q,"correct":false,"reason":"Missing the key idea."}`, q.ItemID)
		}
		grades.WriteString(`]}`)
		body = grades.String()
	case strings.Contains(user, "flashcards"):
		p.mu.Lock()
		p.flashCalls++
		calls := p.flashCalls
		p.mu.Unlock()
		if calls == 1 {
			body = "sure, here are some cards!"
		} else {
			body = `{"items":[` +
				`{"type":"flashcard","prompt":"What do mitochondria produce?","answer":"ATP","citations":[1]},` +
				`{"type":"flashcard","prompt":"What captures light?","answer":"Chlorophyll","citations":[2]}]}`
		}
	case strings.Contains(user, "quiz questions"):
		body = `{"items":[` +
			`{"type":"multiple_choice","prompt":"What do mitochondria produce?","choices":["ATP","DNA","RNA"],"correct_index":0,"explanation":"Mitochondria produce ATP [1].","citations":[1]},` +
			`{"type":"short_answer","prompt":"What captures light in plants?","answer":"Chlorophyll","explanation":"Chlorophyll absorbs light [2].","citations":[2]}]}`
	default:
		body = "unexpected prompt"
	}
	return &providers.Completion{Text: body, Model: "mock-1"}, nil
}

type studyItemView struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	Prompt       string   `json:"prompt"`
	Answer       string   `json:"answer"`
	Choices      []string `json:"choices"`
	CorrectIndex *int     `json:"correct_index"`
	Known        *bool    `json:"known"`
	Citations    []any    `json:"citations"`
}

// Stage 2 acceptance (backend slice): flag off hides everything;
// flag on, owner generates flashcards (repair retry) and a quiz,
// items validate/save/reopen with citations; recipient studies,
// reviews and attempts but cannot generate or edit; stranger sees
// nothing; short-answer grading + override; export carries study
// data; account deletion cascades attempts/review state.
func TestIntegrationStudyGeneration(t *testing.T) {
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
		masterKey[i] = byte(i + 7)
	}
	provider := &studyProvider{}
	factory := func(providers.Config) (providers.Provider, error) { return provider, nil }
	enq := &fakeEnqueuer{}
	mkRouter := func(study bool) http.Handler {
		return httpapi.NewRouter(httpapi.Options{
			Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
			DB:              pool,
			Pool:            pool,
			AllowedOrigin:   "http://localhost:5173",
			PasswordParams:  auth.PasswordParams{MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32},
			SessionTTL:      time.Hour,
			MasterKey:       masterKey,
			Blobs:           blobs,
			Enqueuer:        enq,
			ProviderFactory: factory,
			RateLimits:      httpapi.RateLimitConfig{GenerationLimit: 100},
			StudyEnabled:    study,
		})
	}
	router := mkRouter(true)
	ring, err := providers.NewSingleKeyCipher(masterKey)
	require.NoError(t, err)
	genSvc := &outputs.Service{
		Store:       q,
		Connections: providers.NewConnectionService(q, ring, providers.ConnectionOptions{ProviderFactory: factory}),
	}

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
	alice := &client{t: t, router: router} // owner
	bob := &client{t: t, router: router}   // recipient
	dave := &client{t: t, router: router}  // member
	eve := &client{t: t, router: router}   // stranger
	aliceID := signup(alice, "alice-study@example.com")
	bobID := signup(bob, "bob-study@example.com")
	daveID := signup(dave, "dave-study@example.com")
	signup(eve, "eve-study@example.com")

	code, body := alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Bio"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	notebookID := pgtype.UUID{Valid: true}
	require.NoError(t, notebookID.Scan(nb.ID))
	for userID, role := range map[pgtype.UUID]string{bobID: "recipient", daveID: "member"} {
		_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
			NotebookID: notebookID, UserID: userID, Role: role, AddedBy: aliceID,
		})
		require.NoError(t, err)
	}
	mkSource := func(title, text string) {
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
	}
	mkSource("Cells", "Mitochondria produce ATP in cells.")
	mkSource("Plants", "Chlorophyll absorbs light in plants.")

	code, body = alice.do(http.MethodPost, "/api/v1/connections",
		`{"kind":"api_key","api_key":"sk-test-1234"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var conn struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &conn))
	code, _ = alice.do(http.MethodPatch, "/api/v1/connections/"+conn.ID, `{"default_model":"mock-1"}`)
	require.Equal(t, http.StatusOK, code)

	// Flag off: generation and study endpoints answer 403.
	aliceOff := &client{t: t, router: mkRouter(false), cookie: alice.cookie}
	code, body = aliceOff.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"flashcards","item_count":2}`)
	assert.Equal(t, http.StatusForbidden, code, string(body))
	assert.Contains(t, string(body), "feature_disabled")

	// Recipient cannot generate; bad counts are 400s.
	code, _ = bob.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"flashcards","item_count":2}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
		`{"kind":"quiz","item_count":99}`)
	assert.Equal(t, http.StatusBadRequest, code)

	generate := func(kind string) string {
		from := len(enq.generated)
		code, body := alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs",
			fmt.Sprintf(`{"kind":%q,"item_count":2}`, kind))
		require.Equal(t, http.StatusAccepted, code, string(body))
		var out outputView
		require.NoError(t, json.Unmarshal(body, &out))
		require.Len(t, enq.generated, from+1)
		require.NoError(t, genSvc.Run(ctx, enq.generated[from], 1, 3))
		return out.ID
	}
	listItems := func(c *client, outputID string) []studyItemView {
		code, body := c.do(http.MethodGet, "/api/v1/outputs/"+outputID+"/study-items", "")
		require.Equal(t, http.StatusOK, code, string(body))
		var list struct {
			Items []studyItemView `json:"items"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		return list.Items
	}

	// Flashcards: invalid JSON repaired once, items saved + reopen.
	deckID := generate("flashcards")
	cards := listItems(alice, deckID)
	require.Len(t, cards, 2)
	assert.Equal(t, "flashcard", cards[0].Type)
	assert.NotEmpty(t, cards[0].Citations, "every item stores its citations")
	assert.Nil(t, cards[0].Known)

	// Recipient reviews (own progress), cannot edit; stranger 404.
	code, body = bob.do(http.MethodPost, "/api/v1/study-items/"+cards[0].ID+"/review", `{"known":true}`)
	require.Equal(t, http.StatusOK, code, string(body))
	bobCards := listItems(bob, deckID)
	require.NotNil(t, bobCards[0].Known)
	assert.True(t, *bobCards[0].Known)
	assert.Nil(t, listItems(alice, deckID)[0].Known, "progress is per user")
	code, _ = bob.do(http.MethodPatch, "/api/v1/study-items/"+cards[0].ID, `{"prompt":"Hacked?"}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = eve.do(http.MethodGet, "/api/v1/outputs/"+deckID+"/study-items", "")
	assert.Equal(t, http.StatusNotFound, code)

	// Member edits a card; invalid edit is a 400.
	code, body = dave.do(http.MethodPatch, "/api/v1/study-items/"+cards[1].ID,
		`{"prompt":"Which pigment captures light?"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	code, _ = dave.do(http.MethodPatch, "/api/v1/study-items/"+cards[1].ID, `{"answer":""}`)
	assert.Equal(t, http.StatusBadRequest, code)

	// Quiz: recipient attempts; MCQ graded server-side, short
	// answer graded on alice's... no — the caller's connection.
	// Bob has none, so his short answer records ungraded; alice's
	// attempt grades with reasoning, then override flips it.
	quizID := generate("quiz")
	questions := listItems(bob, quizID)
	require.Len(t, questions, 2)
	submit := func(c *client, payload string) []struct {
		ID          string `json:"id"`
		Correct     *bool  `json:"correct"`
		GradingNote string `json:"grading_note"`
		Overridden  bool   `json:"overridden"`
	} {
		code, body := c.do(http.MethodPost, "/api/v1/outputs/"+quizID+"/attempts", payload)
		require.Equal(t, http.StatusCreated, code, string(body))
		var list struct {
			Items []struct {
				ID          string `json:"id"`
				Correct     *bool  `json:"correct"`
				GradingNote string `json:"grading_note"`
				Overridden  bool   `json:"overridden"`
			} `json:"items"`
		}
		require.NoError(t, json.Unmarshal(body, &list))
		return list.Items
	}
	answers := fmt.Sprintf(`{"answers":[{"item_id":%q,"choice_index":0},{"item_id":%q,"answer_text":"chlorophyll"}]}`,
		questions[0].ID, questions[1].ID)
	bobAttempts := submit(bob, answers)
	require.Len(t, bobAttempts, 2)
	require.NotNil(t, bobAttempts[0].Correct)
	assert.True(t, *bobAttempts[0].Correct, "MCQ graded server-side")
	assert.Nil(t, bobAttempts[1].Correct, "no connection: ungraded, not wrong")

	aliceAttempts := submit(alice, answers)
	require.NotNil(t, aliceAttempts[1].Correct)
	assert.False(t, *aliceAttempts[1].Correct)
	assert.Contains(t, aliceAttempts[1].GradingNote, "Missing the key idea")
	code, body = alice.do(http.MethodPatch, "/api/v1/study-attempts/"+aliceAttempts[1].ID,
		`{"correct":true}`)
	require.Equal(t, http.StatusOK, code, string(body))
	var overridden struct {
		Correct    *bool `json:"correct"`
		Overridden bool  `json:"overridden"`
	}
	require.NoError(t, json.Unmarshal(body, &overridden))
	require.NotNil(t, overridden.Correct)
	assert.True(t, *overridden.Correct, "I was right")
	assert.True(t, overridden.Overridden)
	// Bob cannot override alice's attempt.
	code, _ = bob.do(http.MethodPatch, "/api/v1/study-attempts/"+aliceAttempts[1].ID,
		`{"correct":false}`)
	assert.Equal(t, http.StatusNotFound, code)

	// Attempt history is the caller's own.
	code, body = bob.do(http.MethodGet, "/api/v1/outputs/"+quizID+"/attempts", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), bobAttempts[0].ID)
	assert.NotContains(t, string(body), aliceAttempts[0].ID)

	// Export carries study items, own attempts and review state.
	code, body = alice.do(http.MethodGet, "/api/v1/me/export", "")
	require.Equal(t, http.StatusOK, code, string(body))
	for _, key := range []string{`"study_items"`, `"study_attempts"`, `"study_review_state"`,
		"What do mitochondria produce?"} {
		assert.Contains(t, string(body), key)
	}

	// Deleting bob cascades his attempts/review state; items stay.
	code, body = bob.do(http.MethodDelete, "/api/v1/me",
		`{"password":"not-a-real-password-test-fixture"}`)
	require.Equal(t, http.StatusNoContent, code, string(body))
	quizUUID := pgtype.UUID{Valid: true}
	require.NoError(t, quizUUID.Scan(quizID))
	remaining, err := q.ListStudyAttemptsByUserOutput(ctx, db.ListStudyAttemptsByUserOutputParams{
		UserID: bobID, OutputID: quizUUID, Limit: 10,
	})
	require.NoError(t, err)
	assert.Empty(t, remaining, "attempts cascade on account deletion")
	assert.Len(t, listItems(alice, deckID), 2, "deck survives recipient deletion")
}
