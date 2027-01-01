// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
)

// Sentinel service errors (HTTP layer maps them to problem responses).
var (
	// ErrConnectionNotFound covers both missing and foreign connections:
	// ownership failures must not leak existence (404, not 403).
	ErrConnectionNotFound = errors.New("providers: connection not found")
	// ErrInvalidConnectionInput is a client input problem (400).
	ErrInvalidConnectionInput = errors.New("providers: invalid connection input")
	// ErrConnectionNotConfigured means the service lacks a querier or
	// master key (503).
	ErrConnectionNotConfigured = errors.New("providers: connections not configured")
)

// ConnectionQuerier is the sqlc surface ConnectionService needs.
// *db.Queries satisfies it.
type ConnectionQuerier interface {
	CreateProviderConnection(ctx context.Context, arg db.CreateProviderConnectionParams) (db.ProviderConnection, error)
	GetProviderConnection(ctx context.Context, id pgtype.UUID) (db.ProviderConnection, error)
	ListProviderConnectionsByUser(ctx context.Context, userID pgtype.UUID) ([]db.ProviderConnection, error)
	ListProviderConnectionsByUserPage(ctx context.Context, arg db.ListProviderConnectionsByUserPageParams) ([]db.ProviderConnection, error)
	DeleteProviderConnection(ctx context.Context, id pgtype.UUID) error
	TouchProviderConnection(ctx context.Context, id pgtype.UUID) (db.ProviderConnection, error)
	UpdateProviderConnection(ctx context.Context, arg db.UpdateProviderConnectionParams) (db.ProviderConnection, error)
	UpdateProviderConnectionStatus(ctx context.Context, arg db.UpdateProviderConnectionStatusParams) (db.ProviderConnection, error)
	SetProviderConnectionDefaultModel(ctx context.Context, arg db.SetProviderConnectionDefaultModelParams) (db.ProviderConnection, error)
	CountProviderCallsToday(ctx context.Context, userID pgtype.UUID) (db.CountProviderCallsTodayRow, error)
	CreateEvent(ctx context.Context, arg db.CreateEventParams) (db.Event, error)
	// Phase 3B OAuth pending-flow storage (see oauth.go).
	CreateProviderOAuthState(ctx context.Context, arg db.CreateProviderOAuthStateParams) (db.ProviderOauthState, error)
	ConsumeProviderOAuthState(ctx context.Context, stateHash string) (db.ProviderOauthState, error)
	DeleteExpiredProviderOAuthStates(ctx context.Context, expiresAt pgtype.Timestamptz) error
}

// ConnectionOptions customises a ConnectionService (tests inject a fake
// guard/factory; production uses the strict defaults).
type ConnectionOptions struct {
	Guard           *SSRFGuard
	MetaBaseURL     string
	ProviderFactory func(cfg Config) (Provider, error)
	Logger          *slog.Logger
	// Phase 3B OAuth configuration. Empty endpoints fall back to the
	// verified production defaults in oauth.go; tests point them at
	// fixture servers. ChatGPT fields gate the Sign in with ChatGPT
	// flow behind ChatGPTEnabled.
	OpenRouterCallbackURL string
	OpenRouterAuthURL     string
	OpenRouterTokenURL    string
	ChatGPTEnabled        bool
	ChatGPTCallbackURL    string
	ChatGPTHostID         string
	ChatGPTAuthorizeURL   string
	ChatGPTTokenURL       string
	ChatGPTJWKSURL        string
	ChatGPTIssuer         string
	OAuthHTTPClient       *http.Client
	// TranscribeHTTPClient, when set, is used for dictation
	// transcription requests instead of the SSRF-safe default
	// (tests point it at a fixture provider server).
	TranscribeHTTPClient *http.Client
}

// ConnectionService owns provider_connections lifecycle: create (API key
// / Meta key), masked list, delete, test, resolve. Credentials are
// encrypted at rest, never returned to clients, and never logged; every
// provider call made through a resolved provider writes a
// provider_call event for the usage meter.
type ConnectionService struct {
	q        ConnectionQuerier
	cipher   Cipher
	guard    *SSRFGuard
	metaBase string
	factory  func(cfg Config) (Provider, error)
	logger   *slog.Logger
	// Phase 3B OAuth state (see oauth.go). oauthHTTPClient is the
	// client for token-exchange and JWKS requests to the fixed
	// provider endpoints; defaults to the SSRF-safe client.
	openRouterCallbackURL string
	openRouterAuthURL     string
	openRouterTokenURL    string
	chatgptEnabled        bool
	chatgptCallbackURL    string
	chatgptHostID         string
	chatgptAuthorizeURL   string
	chatgptTokenURL       string
	chatgptJWKSURL        string
	chatgptIssuer         string
	oauthHTTPClient       *http.Client
	transcribeHTTPClient  *http.Client
	nowFn                 func() time.Time
	// refreshLocks serialises ChatGPT token refreshes per connection
	// (AI plan section 6) so the rotating refresh token is never
	// spent twice by concurrent resolves in this process.
	refreshLocks sync.Map // string (connection UUID) -> *sync.Mutex
}

// NewConnectionService builds the service. q or cipher may be nil only
// for degraded wiring: calls then fail with ErrConnectionNotConfigured.
func NewConnectionService(q ConnectionQuerier, cipher Cipher, opts ConnectionOptions) *ConnectionService {
	guard := opts.Guard
	if guard == nil {
		guard = DefaultSSRFGuard()
	}
	metaBase := strings.TrimSuffix(opts.MetaBaseURL, "/")
	if metaBase == "" {
		metaBase = MetaBaseURL
	}
	oauthClient := opts.OAuthHTTPClient
	if oauthClient == nil {
		oauthClient = SafeHTTPClient(guard)
	}
	transcribeClient := opts.TranscribeHTTPClient
	if transcribeClient == nil {
		transcribeClient = SafeHTTPClient(guard)
	}
	svc := &ConnectionService{
		q:                     q,
		cipher:                cipher,
		guard:                 guard,
		metaBase:              metaBase,
		logger:                opts.Logger,
		openRouterCallbackURL: strings.TrimSpace(opts.OpenRouterCallbackURL),
		openRouterAuthURL:     firstNonEmpty(opts.OpenRouterAuthURL, DefaultOpenRouterAuthURL),
		openRouterTokenURL:    firstNonEmpty(opts.OpenRouterTokenURL, DefaultOpenRouterTokenURL),
		chatgptEnabled:        opts.ChatGPTEnabled,
		chatgptCallbackURL:    strings.TrimSpace(opts.ChatGPTCallbackURL),
		chatgptHostID:         strings.TrimSpace(opts.ChatGPTHostID),
		chatgptAuthorizeURL:   firstNonEmpty(opts.ChatGPTAuthorizeURL, DefaultChatGPTAuthorizeURL),
		chatgptTokenURL:       firstNonEmpty(opts.ChatGPTTokenURL, DefaultChatGPTTokenURL),
		chatgptJWKSURL:        firstNonEmpty(opts.ChatGPTJWKSURL, DefaultChatGPTJWKSURL),
		chatgptIssuer:         firstNonEmpty(opts.ChatGPTIssuer, DefaultChatGPTIssuer),
		oauthHTTPClient:       oauthClient,
		transcribeHTTPClient:  transcribeClient,
	}
	if opts.ProviderFactory != nil {
		svc.factory = opts.ProviderFactory
	} else {
		svc.factory = func(cfg Config) (Provider, error) {
			return NewProviderWithGuard(cfg, guard)
		}
	}
	return svc
}

// Configured reports whether create/resolve can work.
func (s *ConnectionService) Configured() bool {
	return s != nil && s.q != nil && s.cipher != nil
}

func (s *ConnectionService) requireConfigured() error {
	if !s.Configured() {
		return ErrConnectionNotConfigured
	}
	return nil
}

// CreateInput is the validated-create payload (already JSON-decoded by
// the HTTP layer). APIKey is the plaintext credential being stored.
type CreateInput struct {
	Kind string
	// Provider is an optional preset id from the API-key provider
	// dropdown (see ProviderPresets). When set, the server picks
	// kind/adapter/base URL; a client base URL or adapter that
	// disagrees with the preset is rejected, so presets stay pinned
	// to their allowlisted hosts. "custom" keeps the client-supplied
	// adapter/base URL under the existing SSRF rules.
	Provider     string
	Adapter      string
	APIKey       string
	BaseURL      string
	DefaultModel string
	Label        string
}

// ConnectionView is the client-safe projection of a connection row:
// label plus the credential's last 4 characters, never the secret.
type ConnectionView struct {
	ID              pgtype.UUID
	Kind            string
	Adapter         string
	BaseURL         string
	DefaultModel    string
	Label           string
	Status          string
	CredentialLast4 string
	LastUsedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func viewOf(row db.ProviderConnection, credentialLast4 string) ConnectionView {
	view := ConnectionView{
		ID:              row.ID,
		Kind:            row.Kind,
		Adapter:         row.Adapter,
		Label:           row.Label,
		Status:          row.Status,
		CredentialLast4: credentialLast4,
		CreatedAt:       row.CreatedAt.Time,
		UpdatedAt:       row.UpdatedAt.Time,
	}
	if row.BaseUrl.Valid {
		view.BaseURL = row.BaseUrl.String
	}
	if row.DefaultModel.Valid {
		view.DefaultModel = row.DefaultModel.String
	}
	if row.LastUsedAt.Valid {
		t := row.LastUsedAt.Time
		view.LastUsedAt = &t
	}
	return view
}

// last4For decrypts a row solely to derive its masked hint; failures
// yield "" (the row still lists, without leaking anything).
func (s *ConnectionService) last4For(row db.ProviderConnection) string {
	if s == nil || s.cipher == nil || len(row.CredentialEnc) == 0 {
		return ""
	}
	if ConnectionKind(row.Kind) == ConnectionChatGPTPlan {
		// The stored credential is an encrypted JSON token bundle;
		// its tail is not a user-recognisable mask (and would hint
		// at the rotating refresh token), so list views show no
		// credential hint for ChatGPT connections.
		return ""
	}
	plain, err := s.cipher.Decrypt(row.KeyID, row.CredentialEnc, row.Nonce)
	if err != nil {
		return ""
	}
	return Last4(string(plain))
}

func defaultLabel(kind ConnectionKind) string {
	switch kind {
	case ConnectionMeta:
		return "Meta Muse Spark"
	case ConnectionOpenRouter:
		return "OpenRouter"
	default:
		return "API key"
	}
}

func (s *ConnectionService) defaultBaseURL(kind ConnectionKind, adapter ProviderKind) string {
	switch {
	case kind == ConnectionMeta:
		return s.metaBase
	case kind == ConnectionOpenRouter:
		return OpenRouterBaseURL
	case adapter == KindAnthropic:
		return AnthropicBaseURL
	case adapter == KindOpenAIResponses:
		return OpenAIBaseURL
	default:
		return OpenAIBaseURL
	}
}

// Create validates, encrypts and stores a new connection.
func (s *ConnectionService) Create(ctx context.Context, userID pgtype.UUID, in CreateInput) (ConnectionView, error) {
	if err := s.requireConfigured(); err != nil {
		return ConnectionView{}, err
	}
	if !userID.Valid {
		return ConnectionView{}, fmt.Errorf("%w: user is required", ErrInvalidConnectionInput)
	}
	kind := ConnectionKind(strings.TrimSpace(in.Kind))
	if !ValidConnectionKind(kind) {
		return ConnectionView{}, fmt.Errorf("%w: kind %q is not recognised", ErrInvalidConnectionInput, in.Kind)
	}
	var preset *ProviderPreset
	if providerID := strings.TrimSpace(in.Provider); providerID != "" {
		found, ok := LookupProviderPreset(providerID)
		if !ok {
			return ConnectionView{}, fmt.Errorf("%w: provider %q is not recognised", ErrInvalidConnectionInput, in.Provider)
		}
		preset = &found
		if preset.ID != "custom" {
			// Presets are server-pinned: refuse a client adapter or
			// base URL that disagrees instead of silently honouring
			// it (that would turn the preset into an SSRF bypass).
			if adapterInput := strings.TrimSpace(in.Adapter); adapterInput != "" && ProviderKind(adapterInput) != preset.Adapter {
				return ConnectionView{}, fmt.Errorf("%w: adapter does not match provider %q", ErrInvalidConnectionInput, preset.ID)
			}
			if baseInput := strings.TrimSuffix(strings.TrimSpace(in.BaseURL), "/"); baseInput != "" && baseInput != preset.BaseURL {
				return ConnectionView{}, fmt.Errorf("%w: base_url does not match provider %q", ErrInvalidConnectionInput, preset.ID)
			}
			kind = preset.Kind
		}
	}
	switch kind {
	case ConnectionAPIKey, ConnectionMeta, ConnectionOpenRouter:
		// Direct-create kinds for Phase 3A. chatgpt_plan arrives via
		// the Phase 3B OAuth flow; local_endpoint is browser-side.
	default:
		return ConnectionView{}, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: fmt.Sprintf("kind %q cannot be created with an API key", kind),
		}
	}
	adapterInput := strings.TrimSpace(in.Adapter)
	adapter := KindOpenAIChat // default for meta/openrouter/api_key creates
	if preset != nil && preset.ID != "custom" {
		adapter = preset.Adapter
	} else if adapterInput != "" {
		adapter = ProviderKind(adapterInput)
	}
	if !adapter.Valid() || !adapter.Implemented() {
		return ConnectionView{}, fmt.Errorf("%w: adapter %q is not recognised", ErrInvalidConnectionInput, in.Adapter)
	}
	apiKey := strings.TrimSpace(in.APIKey)
	if apiKey == "" {
		return ConnectionView{}, fmt.Errorf("%w: api_key is required", ErrInvalidConnectionInput)
	}
	if len(apiKey) > 512 {
		return ConnectionView{}, fmt.Errorf("%w: api_key is too long", ErrInvalidConnectionInput)
	}
	if strings.ContainsAny(apiKey, " \t\r\n") {
		return ConnectionView{}, fmt.Errorf("%w: api_key must not contain whitespace", ErrInvalidConnectionInput)
	}
	label := strings.TrimSpace(in.Label)
	if label == "" && preset != nil && preset.ID != "custom" && kind == ConnectionAPIKey {
		label = preset.Label
	}
	if label == "" {
		label = defaultLabel(kind)
	}
	if len(label) > 100 {
		return ConnectionView{}, fmt.Errorf("%w: label must be at most 100 characters", ErrInvalidConnectionInput)
	}
	defaultModel := strings.TrimSpace(in.DefaultModel)
	if len(defaultModel) > 200 {
		return ConnectionView{}, fmt.Errorf("%w: default_model is too long", ErrInvalidConnectionInput)
	}
	baseURL := strings.TrimSpace(in.BaseURL)
	if preset != nil && preset.ID != "custom" {
		// Server-pinned allowlisted host; no client URL to validate.
		// Meta keeps the deployment-configured base (preview hosts).
		baseURL = preset.BaseURL
		if preset.ID == "meta" {
			baseURL = s.metaBase
		}
	} else if baseURL == "" {
		baseURL = s.defaultBaseURL(kind, adapter)
	} else {
		parsed, err := s.guard.ValidateURL(ctx, baseURL)
		if err != nil {
			return ConnectionView{}, fmt.Errorf("%w: %v", ErrInvalidConnectionInput, err)
		}
		baseURL = strings.TrimSuffix(parsed.String(), "/")
	}
	enc, nonce, keyID, err := s.cipher.EncryptString(apiKey)
	if err != nil {
		return ConnectionView{}, fmt.Errorf("providers: encrypt credential: %w", err)
	}
	row, err := s.q.CreateProviderConnection(ctx, db.CreateProviderConnectionParams{
		UserID:        userID,
		Kind:          string(kind),
		Adapter:       string(adapter),
		BaseUrl:       pgtype.Text{String: baseURL, Valid: baseURL != ""},
		DefaultModel:  pgtype.Text{String: defaultModel, Valid: defaultModel != ""},
		CredentialEnc: enc,
		Nonce:         nonce,
		KeyID:         keyID,
		Label:         label,
		Meta:          []byte("{}"),
		Status:        "active",
	})
	if err != nil {
		return ConnectionView{}, fmt.Errorf("providers: store connection: %w", err)
	}
	added := map[string]any{
		"connection_id": row.ID.String(),
		"kind":          row.Kind,
		"adapter":       row.Adapter,
	}
	if preset != nil {
		added["provider"] = preset.ID
	}
	_ = s.logEvent(ctx, userID, "connection_added", added)
	return viewOf(row, Last4(apiKey)), nil
}

// List returns the user's connections, masked. Internal callers that
// must scan every connection (default-connection resolution, ingest,
// output jobs) use this unbounded form; the list endpoint uses
// ListPage so only one page is fetched and decrypted.
func (s *ConnectionService) List(ctx context.Context, userID pgtype.UUID) ([]ConnectionView, error) {
	if err := s.requireConfigured(); err != nil {
		return nil, err
	}
	rows, err := s.q.ListProviderConnectionsByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("providers: list connections: %w", err)
	}
	return s.viewsOf(rows), nil
}

// ListPage returns one page of the user's connections, masked, paging
// in SQL. Only rows on the page are decrypted for their last-4 hint.
// limit/offset are expected already resolved and clamped by the HTTP
// layer (see listPage32); negative values are floored at 0 here so a
// stray caller cannot produce a negative LIMIT/OFFSET SQL error.
func (s *ConnectionService) ListPage(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]ConnectionView, error) {
	if err := s.requireConfigured(); err != nil {
		return nil, err
	}
	if limit < 0 {
		limit = 0
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.q.ListProviderConnectionsByUserPage(ctx, db.ListProviderConnectionsByUserPageParams{
		UserID: userID, Limit: limit, Offset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("providers: list connections page: %w", err)
	}
	return s.viewsOf(rows), nil
}

func (s *ConnectionService) viewsOf(rows []db.ProviderConnection) []ConnectionView {
	views := make([]ConnectionView, 0, len(rows))
	for _, row := range rows {
		views = append(views, viewOf(row, s.last4For(row)))
	}
	return views
}

// ownedRow loads a connection and enforces ownership.
func (s *ConnectionService) ownedRow(ctx context.Context, userID, id pgtype.UUID) (db.ProviderConnection, error) {
	if err := s.requireConfigured(); err != nil {
		return db.ProviderConnection{}, err
	}
	if !id.Valid {
		return db.ProviderConnection{}, ErrConnectionNotFound
	}
	row, err := s.q.GetProviderConnection(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.ProviderConnection{}, ErrConnectionNotFound
	}
	if err != nil {
		return db.ProviderConnection{}, fmt.Errorf("providers: load connection: %w", err)
	}
	if !row.UserID.Valid || row.UserID != userID {
		return db.ProviderConnection{}, ErrConnectionNotFound
	}
	return row, nil
}

// UpdateDefaultModel sets or clears (empty) a connection's
// default_model. Ownership failures are ErrConnectionNotFound.
func (s *ConnectionService) UpdateDefaultModel(ctx context.Context, userID, id pgtype.UUID, model string) (ConnectionView, error) {
	row, err := s.ownedRow(ctx, userID, id)
	if err != nil {
		return ConnectionView{}, err
	}
	model = strings.TrimSpace(model)
	if len([]rune(model)) > 200 {
		return ConnectionView{}, ErrInvalidConnectionInput
	}
	updated, err := s.q.SetProviderConnectionDefaultModel(ctx, db.SetProviderConnectionDefaultModelParams{
		ID:           row.ID,
		DefaultModel: pgtype.Text{String: model, Valid: model != ""},
	})
	if err != nil {
		return ConnectionView{}, fmt.Errorf("providers: update default model: %w", err)
	}
	return viewOf(updated, s.last4For(updated)), nil
}

// Delete removes a connection the user owns.
func (s *ConnectionService) Delete(ctx context.Context, userID, id pgtype.UUID) error {
	row, err := s.ownedRow(ctx, userID, id)
	if err != nil {
		return err
	}
	if err := s.q.DeleteProviderConnection(ctx, id); err != nil {
		return fmt.Errorf("providers: delete connection: %w", err)
	}
	_ = s.logEvent(ctx, userID, "connection_removed", map[string]any{
		"connection_id": row.ID.String(),
		"kind":          row.Kind,
	})
	return nil
}

// Resolve decrypts a connection into a ready Provider (usage-tracking
// wrapper included) after the ownership check, and touches last_used_at.
func (s *ConnectionService) Resolve(ctx context.Context, userID, id pgtype.UUID) (Provider, ConnectionView, error) {
	row, err := s.ownedRow(ctx, userID, id)
	if err != nil {
		return nil, ConnectionView{}, err
	}
	if row.Status == "disabled" {
		return nil, ConnectionView{}, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: "connection is disabled",
		}
	}
	if ConnectionKind(row.Kind) == ConnectionChatGPTPlan {
		// ChatGPT credentials are a token bundle whose access token
		// expires about hourly; resolveChatGPT refreshes under a
		// per-connection lock when needed (Phase 3B, oauth.go).
		return s.resolveChatGPT(ctx, userID, row)
	}
	plain, err := s.cipher.DecryptString(row.KeyID, row.CredentialEnc, row.Nonce)
	if err != nil {
		return nil, ConnectionView{}, fmt.Errorf("providers: decrypt credential: %w", err)
	}
	cfg := Config{
		Kind:         ProviderKind(row.Adapter),
		APIKey:       plain,
		DefaultModel: textValue(row.DefaultModel),
	}
	if row.BaseUrl.Valid {
		cfg.BaseURL = row.BaseUrl.String
	}
	if ConnectionKind(row.Kind) == ConnectionOpenRouter {
		cfg.Headers = map[string]string{"X-Title": "Pagr"}
	}
	inner, err := s.factory(cfg)
	if err != nil {
		return nil, ConnectionView{}, err
	}
	if _, err := s.q.TouchProviderConnection(ctx, row.ID); err != nil && s.logger != nil {
		s.logger.WarnContext(ctx, "touch connection failed", "connection_id", row.ID.String())
	}
	tracked := &trackedProvider{
		inner:        inner,
		svc:          s,
		userID:       userID,
		connectionID: row.ID,
		adapter:      row.Adapter,
		defaultModel: cfg.DefaultModel,
	}
	return tracked, viewOf(row, Last4(plain)), nil
}

func textValue(t pgtype.Text) string {
	if t.Valid {
		return t.String
	}
	return ""
}

// TestConnection resolves a connection and calls ListModels (the
// Phase 3 test action). Auth failures flip the row to needs_reconnect.
func (s *ConnectionService) TestConnection(ctx context.Context, userID, id pgtype.UUID) ([]Model, error) {
	provider, _, err := s.Resolve(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	models, err := provider.ListModels(ctx)
	if err != nil {
		if IsCode(err, ErrAuthFailed) {
			_, _ = s.q.UpdateProviderConnectionStatus(ctx, db.UpdateProviderConnectionStatusParams{
				ID: id, Status: "needs_reconnect",
			})
		}
		return nil, err
	}
	return models, nil
}

// ListConnectionModels resolves a connection and lists its models.
func (s *ConnectionService) ListConnectionModels(ctx context.Context, userID, id pgtype.UUID) ([]Model, error) {
	provider, _, err := s.Resolve(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	models, err := provider.ListModels(ctx)
	if err != nil {
		if IsCode(err, ErrAuthFailed) {
			_, _ = s.q.UpdateProviderConnectionStatus(ctx, db.UpdateProviderConnectionStatusParams{
				ID: id, Status: "needs_reconnect",
			})
		}
		return nil, err
	}
	return models, nil
}

// UsageToday returns today's provider_call counts for the user.
func (s *ConnectionService) UsageToday(ctx context.Context, userID pgtype.UUID) (db.CountProviderCallsTodayRow, error) {
	if err := s.requireConfigured(); err != nil {
		return db.CountProviderCallsTodayRow{}, err
	}
	row, err := s.q.CountProviderCallsToday(ctx, userID)
	if err != nil {
		return db.CountProviderCallsTodayRow{}, fmt.Errorf("providers: count usage: %w", err)
	}
	return row, nil
}

func (s *ConnectionService) logEvent(ctx context.Context, userID pgtype.UUID, eventType string, payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return events.Log(ctx, s.q, userID, pgtype.UUID{}, eventType, raw)
}

// recordCall writes one provider_call event. Failures are swallowed
// (usage metering must never break a user request) but never logged
// with credential material — payloads carry no secrets by construction.
func (s *ConnectionService) recordCall(userID, connectionID pgtype.UUID, adapter, model, operation, status, errorCode string, usage Usage) {
	if s == nil || s.q == nil {
		return
	}
	payload := map[string]any{
		"connection_id": connectionID.String(),
		"adapter":       adapter,
		"model":         model,
		"operation":     operation,
		"status":        status,
		"tokens_in":     usage.InputTokens,
		"tokens_out":    usage.OutputTokens,
	}
	if errorCode != "" {
		payload["error_code"] = errorCode
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.logEvent(ctx, userID, "provider_call", payload); err != nil && s.logger != nil {
		s.logger.WarnContext(ctx, "record provider_call failed", "operation", operation)
	}
}

// trackedProvider wraps a resolved provider, recording one
// provider_call event per operation.
type trackedProvider struct {
	inner        Provider
	svc          *ConnectionService
	userID       pgtype.UUID
	connectionID pgtype.UUID
	adapter      string
	defaultModel string
}

func (t *trackedProvider) Kind() ProviderKind { return t.inner.Kind() }

func (t *trackedProvider) Capabilities() Capabilities { return t.inner.Capabilities() }

func (t *trackedProvider) modelFor(req ChatRequest) string {
	if strings.TrimSpace(req.Model) != "" {
		return req.Model
	}
	return t.defaultModel
}

func (t *trackedProvider) Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	ch, err := t.inner.Chat(ctx, req)
	if err != nil {
		t.svc.recordCall(t.userID, t.connectionID, t.adapter, t.modelFor(req), "chat", "error", string(CodeOf(err)), Usage{})
		return nil, err
	}
	out := make(chan StreamEvent, 16)
	go func() {
		defer close(out)
		var usage Usage
		status := "ok"
		var errCode ErrorCode
		for ev := range ch {
			if ev.Err != nil && errCode == "" {
				status = "error"
				errCode = CodeOf(ev.Err)
			}
			if ev.Done {
				usage = ev.Usage
			}
			select {
			case out <- ev:
			case <-ctx.Done():
				// Consumer gone; keep draining so the inner
				// stream can finish and usage is recorded.
			}
		}
		t.svc.recordCall(t.userID, t.connectionID, t.adapter, t.modelFor(req), "chat", status, string(errCode), usage)
	}()
	return out, nil
}

func (t *trackedProvider) Complete(ctx context.Context, req ChatRequest) (*Completion, error) {
	completion, err := t.inner.Complete(ctx, req)
	if err != nil {
		t.svc.recordCall(t.userID, t.connectionID, t.adapter, t.modelFor(req), "complete", "error", string(CodeOf(err)), Usage{})
		return nil, err
	}
	t.svc.recordCall(t.userID, t.connectionID, t.adapter, firstNonEmpty(completion.Model, t.modelFor(req)), "complete", "ok", "", completion.Usage)
	return completion, nil
}

func (t *trackedProvider) ListModels(ctx context.Context) ([]Model, error) {
	models, err := t.inner.ListModels(ctx)
	if err != nil {
		t.svc.recordCall(t.userID, t.connectionID, t.adapter, t.defaultModel, "list_models", "error", string(CodeOf(err)), Usage{})
		return nil, err
	}
	t.svc.recordCall(t.userID, t.connectionID, t.adapter, t.defaultModel, "list_models", "ok", "", Usage{})
	return models, nil
}
