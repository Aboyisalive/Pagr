// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

func testUUID(fill byte) pgtype.UUID {
	var b [16]byte
	for i := range b {
		b[i] = fill + byte(i)
	}
	b[6] = 0x40
	b[8] = 0x80
	return pgtype.UUID{Bytes: b, Valid: true}
}

type fakeConnectionQuerier struct {
	mu        sync.Mutex
	rows      map[string]db.ProviderConnection
	oauthRows map[string]db.ProviderOauthState // by state_hash
	events    []db.CreateEventParams
	usageRow  db.CountProviderCallsTodayRow
	createErr error
}

func newFakeConnectionQuerier() *fakeConnectionQuerier {
	return &fakeConnectionQuerier{
		rows:      map[string]db.ProviderConnection{},
		oauthRows: map[string]db.ProviderOauthState{},
	}
}

func (f *fakeConnectionQuerier) CreateProviderConnection(_ context.Context, arg db.CreateProviderConnectionParams) (db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return db.ProviderConnection{}, f.createErr
	}
	row := db.ProviderConnection{
		ID: testUUID(byte(len(f.rows) + 10)), UserID: arg.UserID,
		Kind: arg.Kind, Adapter: arg.Adapter, BaseUrl: arg.BaseUrl,
		DefaultModel: arg.DefaultModel, CredentialEnc: arg.CredentialEnc,
		Nonce: arg.Nonce, KeyID: arg.KeyID, Label: arg.Label,
		Meta: arg.Meta, Status: arg.Status,
		CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
		UpdatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}
	f.rows[row.ID.String()] = row
	return row, nil
}

func (f *fakeConnectionQuerier) GetProviderConnection(_ context.Context, id pgtype.UUID) (db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id.String()]
	if !ok {
		return db.ProviderConnection{}, pgx.ErrNoRows
	}
	return row, nil
}

func (f *fakeConnectionQuerier) ListProviderConnectionsByUser(_ context.Context, userID pgtype.UUID) ([]db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ProviderConnection
	for _, row := range f.rows {
		if row.UserID == userID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeConnectionQuerier) ListProviderConnectionsByUserPage(_ context.Context, arg db.ListProviderConnectionsByUserPageParams) ([]db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ProviderConnection
	for _, row := range f.rows {
		if row.UserID == arg.UserID {
			out = append(out, row)
		}
	}
	// Mimic ORDER BY created_at, id LIMIT/OFFSET.
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Time.Equal(out[j].CreatedAt.Time) {
			return out[i].CreatedAt.Time.Before(out[j].CreatedAt.Time)
		}
		return bytes.Compare(out[i].ID.Bytes[:], out[j].ID.Bytes[:]) < 0
	})
	if int(arg.Offset) >= len(out) {
		return nil, nil
	}
	out = out[arg.Offset:]
	if int(arg.Limit) < len(out) {
		out = out[:arg.Limit]
	}
	return out, nil
}

func (f *fakeConnectionQuerier) DeleteProviderConnection(_ context.Context, id pgtype.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, id.String())
	return nil
}

func (f *fakeConnectionQuerier) TouchProviderConnection(_ context.Context, id pgtype.UUID) (db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[id.String()]
	if !ok {
		return db.ProviderConnection{}, pgx.ErrNoRows
	}
	row.LastUsedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	f.rows[id.String()] = row
	return row, nil
}

func (f *fakeConnectionQuerier) UpdateProviderConnectionStatus(_ context.Context, arg db.UpdateProviderConnectionStatusParams) (db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[arg.ID.String()]
	if !ok {
		return db.ProviderConnection{}, pgx.ErrNoRows
	}
	row.Status = arg.Status
	f.rows[arg.ID.String()] = row
	return row, nil
}

func (f *fakeConnectionQuerier) SetProviderConnectionDefaultModel(_ context.Context, arg db.SetProviderConnectionDefaultModelParams) (db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[arg.ID.String()]
	if !ok {
		return db.ProviderConnection{}, pgx.ErrNoRows
	}
	row.DefaultModel = arg.DefaultModel
	f.rows[arg.ID.String()] = row
	return row, nil
}

func (f *fakeConnectionQuerier) UpdateProviderConnection(_ context.Context, arg db.UpdateProviderConnectionParams) (db.ProviderConnection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[arg.ID.String()]
	if !ok {
		return db.ProviderConnection{}, pgx.ErrNoRows
	}
	row.Kind = arg.Kind
	row.Adapter = arg.Adapter
	row.BaseUrl = arg.BaseUrl
	row.DefaultModel = arg.DefaultModel
	row.CredentialEnc = arg.CredentialEnc
	row.Nonce = arg.Nonce
	row.KeyID = arg.KeyID
	row.Label = arg.Label
	row.Meta = arg.Meta
	row.Status = arg.Status
	row.UpdatedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	f.rows[arg.ID.String()] = row
	return row, nil
}

func (f *fakeConnectionQuerier) CreateProviderOAuthState(_ context.Context, arg db.CreateProviderOAuthStateParams) (db.ProviderOauthState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := db.ProviderOauthState{
		ID:              testUUID(byte(len(f.oauthRows) + 40)),
		UserID:          arg.UserID,
		SessionID:       arg.SessionID,
		Provider:        arg.Provider,
		StateHash:       arg.StateHash,
		CodeVerifierEnc: arg.CodeVerifierEnc,
		VerifierNonce:   arg.VerifierNonce,
		VerifierKeyID:   arg.VerifierKeyID,
		NonceHash:       arg.NonceHash,
		RedirectUri:     arg.RedirectUri,
		ClientID:        arg.ClientID,
		ExpiresAt:       arg.ExpiresAt,
		CreatedAt:       pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}
	f.oauthRows[row.StateHash] = row
	return row, nil
}

func (f *fakeConnectionQuerier) ConsumeProviderOAuthState(_ context.Context, stateHash string) (db.ProviderOauthState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.oauthRows[stateHash]
	if !ok {
		return db.ProviderOauthState{}, pgx.ErrNoRows
	}
	delete(f.oauthRows, stateHash)
	return row, nil
}

func (f *fakeConnectionQuerier) DeleteExpiredProviderOAuthStates(_ context.Context, expiresAt pgtype.Timestamptz) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for hash, row := range f.oauthRows {
		if row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(expiresAt.Time) {
			delete(f.oauthRows, hash)
		}
	}
	return nil
}

func (f *fakeConnectionQuerier) CountProviderCallsToday(_ context.Context, _ pgtype.UUID) (db.CountProviderCallsTodayRow, error) {
	return f.usageRow, nil
}

func (f *fakeConnectionQuerier) CreateEvent(_ context.Context, arg db.CreateEventParams) (db.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, arg)
	return db.Event{UserID: arg.UserID, Type: arg.Type, Payload: arg.Payload}, nil
}

func (f *fakeConnectionQuerier) eventTypes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		out = append(out, e.Type)
	}
	return out
}

func (f *fakeConnectionQuerier) eventPayloads(typ string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.events {
		if e.Type == typ {
			out = append(out, string(e.Payload))
		}
	}
	return out
}

type capturedFactory struct {
	cfg   Config
	calls int
	err   error
}

func (c *capturedFactory) build(cfg Config) (Provider, error) {
	c.calls++
	c.cfg = cfg
	if c.err != nil {
		return nil, c.err
	}
	return &MockProvider{ModelID: "mock-1"}, nil
}

func newTestService(t *testing.T, factory *capturedFactory) (*ConnectionService, *fakeConnectionQuerier, *Keyring) {
	t.Helper()
	ring, err := NewSingleKeyCipher(testMasterKey())
	require.NoError(t, err)
	fake := newFakeConnectionQuerier()
	guard := &SSRFGuard{LookupIP: fakeResolver(map[string][]string{
		"public.example": {"93.184.216.34"},
	})}
	opts := ConnectionOptions{Guard: guard}
	if factory != nil {
		opts.ProviderFactory = factory.build
	}
	return NewConnectionService(fake, ring, opts), fake, ring
}

func TestConnectionCreateMetaDefaultsAndEncryption(t *testing.T) {
	svc, fake, _ := newTestService(t, nil)
	user := testUUID(1)
	view, err := svc.Create(context.Background(), user, CreateInput{
		Kind:   "meta",
		APIKey: "meta-secret-key-9999",
	})
	require.NoError(t, err)
	assert.Equal(t, "meta", view.Kind)
	assert.Equal(t, "openai_chat", view.Adapter)
	assert.Equal(t, MetaBaseURL, view.BaseURL)
	assert.Equal(t, "Meta Muse Spark", view.Label)
	assert.Equal(t, "active", view.Status)
	assert.Equal(t, "9999", view.CredentialLast4)

	fake.mu.Lock()
	require.Len(t, fake.rows, 1)
	var row db.ProviderConnection
	for _, r := range fake.rows {
		row = r
	}
	fake.mu.Unlock()
	// Stored credential is ciphertext, never the plaintext key.
	assert.NotContains(t, string(row.CredentialEnc), "meta-secret-key-9999")
	assert.Equal(t, "v1", row.KeyID)
	assert.Contains(t, fake.eventTypes(), "connection_added")
	for _, payload := range fake.eventPayloads("connection_added") {
		assert.NotContains(t, payload, "meta-secret-key-9999")
	}
}

func TestConnectionCreateValidation(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	user := testUUID(2)
	cases := []CreateInput{
		{Kind: "bogus", APIKey: "k"},
		{Kind: "api_key", APIKey: ""},
		{Kind: "api_key", APIKey: "has space in key"},
		{Kind: "api_key", APIKey: "ok-key-1234", BaseURL: "http://93.184.216.34/v1"},
		{Kind: "api_key", APIKey: "ok-key-1234", BaseURL: "https://127.0.0.1/v1"},
		{Kind: "api_key", APIKey: "ok-key-1234", Adapter: "bogus"},
	}
	for _, in := range cases {
		_, err := svc.Create(context.Background(), user, in)
		assert.Error(t, err, "%+v", in)
	}
	// chatgpt_plan / local_endpoint cannot be created with a pasted key.
	_, err := svc.Create(context.Background(), user, CreateInput{Kind: "chatgpt_plan", APIKey: "ok-key-1234"})
	require.Error(t, err)
	assert.Equal(t, ErrUnsupportedRequest, CodeOf(err))
}

func TestConnectionCreateAnthropicCustomBase(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	view, err := svc.Create(context.Background(), testUUID(3), CreateInput{
		Kind:         "api_key",
		Adapter:      "anthropic",
		APIKey:       "anthropic-key-4321",
		BaseURL:      "https://public.example/v1",
		DefaultModel: "claude-test",
		Label:        "Work key",
	})
	require.NoError(t, err)
	assert.Equal(t, "anthropic", view.Adapter)
	assert.Equal(t, "https://public.example/v1", view.BaseURL)
	assert.Equal(t, "claude-test", view.DefaultModel)
	assert.Equal(t, "Work key", view.Label)
}

func TestConnectionListMaskedAndOwnership(t *testing.T) {
	svc, fake, _ := newTestService(t, nil)
	ctx := context.Background()
	alice, bob := testUUID(4), testUUID(5)
	created, err := svc.Create(ctx, alice, CreateInput{Kind: "api_key", APIKey: "alice-key-7777"})
	require.NoError(t, err)

	views, err := svc.List(ctx, alice)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, "7777", views[0].CredentialLast4)

	views, err = svc.List(ctx, bob)
	require.NoError(t, err)
	assert.Empty(t, views)

	// Foreign resolve/delete are indistinguishable from missing.
	_, _, err = svc.Resolve(ctx, bob, created.ID)
	assert.True(t, errors.Is(err, ErrConnectionNotFound))
	assert.True(t, errors.Is(svc.Delete(ctx, bob, created.ID), ErrConnectionNotFound))
	_, _, err = svc.Resolve(ctx, alice, testUUID(99))
	assert.True(t, errors.Is(err, ErrConnectionNotFound))

	require.NoError(t, svc.Delete(ctx, alice, created.ID))
	assert.Contains(t, fake.eventTypes(), "connection_removed")
	assert.Empty(t, fake.rows)
}

func TestConnectionResolveDecryptsAndTracksUsage(t *testing.T) {
	factory := &capturedFactory{}
	svc, fake, _ := newTestService(t, factory)
	ctx := context.Background()
	user := testUUID(6)
	created, err := svc.Create(ctx, user, CreateInput{
		Kind:         "meta",
		APIKey:       "meta-secret-key-5555",
		DefaultModel: "muse-spark-1.3",
	})
	require.NoError(t, err)

	provider, view, err := svc.Resolve(ctx, user, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "5555", view.CredentialLast4)
	assert.Equal(t, "meta-secret-key-5555", factory.cfg.APIKey)
	assert.Equal(t, MetaBaseURL, factory.cfg.BaseURL)
	assert.Equal(t, "muse-spark-1.3", factory.cfg.DefaultModel)

	completion, err := provider.Complete(ctx, ChatRequest{
		Messages: []Message{{Role: RoleUser, Content: "ping"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "mock reply: ping", completion.Text)

	calls := fake.eventPayloads("provider_call")
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0], `"operation":"complete"`)
	assert.Contains(t, calls[0], `"status":"ok"`)
	assert.Contains(t, calls[0], `"tokens_out":3`)
	assert.NotContains(t, calls[0], "meta-secret-key-5555")

	models, err := svc.TestConnection(ctx, user, created.ID)
	require.NoError(t, err)
	assert.Len(t, models, 1)
	assert.Len(t, fake.eventPayloads("provider_call"), 2)
}

func TestConnectionTestAuthFailureMarksReconnect(t *testing.T) {
	factory := &capturedFactory{err: &ProviderError{Code: ErrAuthFailed, Message: "nope"}}
	// Factory error happens at Resolve; use a provider-level failure
	// instead by returning a failing mock.
	svc, fake, _ := newTestService(t, nil)
	svc.factory = func(cfg Config) (Provider, error) {
		_ = factory
		return &MockProvider{Err: &ProviderError{Code: ErrAuthFailed, Message: "bad key"}}, nil
	}
	ctx := context.Background()
	user := testUUID(7)
	created, err := svc.Create(ctx, user, CreateInput{Kind: "api_key", APIKey: "bad-key-1111"})
	require.NoError(t, err)
	_, err = svc.TestConnection(ctx, user, created.ID)
	require.Error(t, err)
	assert.Equal(t, ErrAuthFailed, CodeOf(err))
	row := fake.rows[created.ID.String()]
	assert.Equal(t, "needs_reconnect", row.Status)
}

func TestConnectionUsageToday(t *testing.T) {
	svc, fake, _ := newTestService(t, nil)
	fake.usageRow = db.CountProviderCallsTodayRow{
		Calls: 5, OkCalls: 4, ErrorCalls: 1, TokensIn: 100, TokensOut: 40,
	}
	row, err := svc.UsageToday(context.Background(), testUUID(8))
	require.NoError(t, err)
	assert.Equal(t, int64(5), row.Calls)
	assert.Equal(t, int64(40), row.TokensOut)
}

func TestConnectionServiceNotConfigured(t *testing.T) {
	svc := NewConnectionService(nil, nil, ConnectionOptions{})
	assert.False(t, svc.Configured())
	_, err := svc.Create(context.Background(), testUUID(9), CreateInput{Kind: "meta", APIKey: "k"})
	assert.True(t, errors.Is(err, ErrConnectionNotConfigured))
}

func TestConnectionCreateProviderPresets(t *testing.T) {
	svc, fake, _ := newTestService(t, nil)
	user := testUUID(21)
	cases := []struct {
		provider string
		kind     string
		adapter  string
		baseURL  string
		label    string
	}{
		{"nvidia", "api_key", "openai_chat", NvidiaBaseURL, "NVIDIA"},
		{"google", "api_key", "openai_chat", GoogleBaseURL, "Google"},
		{"meta", "meta", "openai_chat", MetaBaseURL, "Meta Muse Spark"},
		{"openai", "api_key", "openai_chat", OpenAIBaseURL, "OpenAI"},
		{"openrouter", "openrouter", "openai_chat", OpenRouterBaseURL, "OpenRouter"},
		// Anthropic is the native Messages adapter, not openai_chat.
		{"anthropic", "api_key", "anthropic", AnthropicBaseURL, "Anthropic"},
		{"deepseek", "api_key", "openai_chat", DeepSeekBaseURL, "DeepSeek"},
	}
	for _, tc := range cases {
		view, err := svc.Create(context.Background(), user, CreateInput{
			// The client kind is overridden by the preset.
			Kind: "api_key", Provider: tc.provider, APIKey: "preset-key-4242",
		})
		require.NoError(t, err, tc.provider)
		assert.Equal(t, tc.kind, view.Kind, tc.provider)
		assert.Equal(t, tc.adapter, view.Adapter, tc.provider)
		assert.Equal(t, tc.baseURL, view.BaseURL, tc.provider)
		assert.Equal(t, tc.label, view.Label, tc.provider)
		assert.Equal(t, "4242", view.CredentialLast4, tc.provider)
	}
	for _, payload := range fake.eventPayloads("connection_added") {
		assert.NotContains(t, payload, "preset-key-4242")
	}
}

func TestConnectionCreateProviderPresetRejectsClientHost(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	user := testUUID(22)
	// A preset must not be repointed at a client host or adapter.
	for _, in := range []CreateInput{
		{Kind: "api_key", Provider: "nvidia", APIKey: "k-1234", BaseURL: "https://public.example/v1"},
		{Kind: "api_key", Provider: "google", APIKey: "k-1234", Adapter: "anthropic"},
		{Kind: "api_key", Provider: "anthropic", APIKey: "k-1234", BaseURL: "https://public.example/v1"},
		{Kind: "api_key", Provider: "anthropic", APIKey: "k-1234", Adapter: "openai_chat"},
		{Kind: "api_key", Provider: "deepseek", APIKey: "k-1234", BaseURL: "https://public.example/v1"},
		{Kind: "api_key", Provider: "deepseek", APIKey: "k-1234", Adapter: "anthropic"},
		{Kind: "api_key", Provider: "bogus-provider", APIKey: "k-1234"},
	} {
		_, err := svc.Create(context.Background(), user, in)
		assert.ErrorIs(t, err, ErrInvalidConnectionInput, "%+v", in)
	}
	// Custom keeps the existing SSRF-validated custom endpoint path.
	view, err := svc.Create(context.Background(), user, CreateInput{
		Kind: "api_key", Provider: "custom", APIKey: "k-1234",
		BaseURL: "https://public.example/v1", Label: "Mine",
	})
	require.NoError(t, err)
	assert.Equal(t, "https://public.example/v1", view.BaseURL)
	assert.Equal(t, "Mine", view.Label)
	_, err = svc.Create(context.Background(), user, CreateInput{
		Kind: "api_key", Provider: "custom", APIKey: "k-1234",
		BaseURL: "https://127.0.0.1/v1",
	})
	assert.Error(t, err)
}

// countingCipher wraps a Cipher and counts Decrypt calls, so the
// ListPage test can prove only the returned page is decrypted.
type countingCipher struct {
	Cipher
	decrypts int
}

func (c *countingCipher) Decrypt(keyID string, ciphertext, nonce []byte) ([]byte, error) {
	c.decrypts++
	return c.Cipher.Decrypt(keyID, ciphertext, nonce)
}

func TestConnectionListPageDecryptsOnlyPage(t *testing.T) {
	svc, _, ring := newTestService(t, nil)
	counting := &countingCipher{Cipher: ring}
	svc.cipher = counting
	ctx := context.Background()
	user := testUUID(6)
	for _, key := range []string{"page-key-1111", "page-key-2222", "page-key-3333"} {
		_, err := svc.Create(ctx, user, CreateInput{Kind: "api_key", APIKey: key})
		require.NoError(t, err)
	}

	counting.decrypts = 0
	views, err := svc.ListPage(ctx, user, 1, 1)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, "2222", views[0].CredentialLast4)
	assert.Equal(t, 1, counting.decrypts, "only the page row is decrypted")

	counting.decrypts = 0
	views, err = svc.ListPage(ctx, user, 2, 2)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, "3333", views[0].CredentialLast4)
	assert.Equal(t, 1, counting.decrypts)

	views, err = svc.ListPage(ctx, user, 10, 99)
	require.NoError(t, err)
	assert.Empty(t, views)

	// Negative limit/offset floor at 0 rather than erroring in SQL.
	views, err = svc.ListPage(ctx, user, -5, -5)
	require.NoError(t, err)
	assert.Empty(t, views)

	// The unbounded List still sees (and decrypts) every connection
	// for internal callers.
	counting.decrypts = 0
	views, err = svc.List(ctx, user)
	require.NoError(t, err)
	assert.Len(t, views, 3)
	assert.Equal(t, 3, counting.decrypts)
}
