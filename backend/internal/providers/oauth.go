// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Phase 3B OAuth connection flows (AI integration plan sections 5.2, 5.3
// and 6): OpenRouter OAuth PKCE and Sign in with ChatGPT (ChatGPT plan
// usage) behind its feature flag. Provider endpoints below were verified
// against the live provider docs in Dec 2026 (OpenRouter OAuth PKCE guide;
// OpenAI "Sign in with ChatGPT" open-source sign-in, token reference and
// errors pages); deployment-specific values (callbacks, host id) come
// from configuration.
//
// Shared invariants for both flows:
//   - Authorization attempts are stored server-side for 10 minutes, keyed
//     to the initiating user and session (provider_oauth_states). Only
//     the SHA-256 hash of the random state is stored; the PKCE verifier
//     is stored encrypted with the credential cipher.
//   - Callback consumption is single-use and atomic (DELETE ... RETURNING
//     by state hash) with a constant-time comparison of the state hash.
//     Wrong, expired, replayed or foreign-session states are rejected
//     before any code exchange happens.
//   - Codes, verifiers and tokens are secrets: they are scrubbed from
//     upstream error bodies and never logged (the scrubbing logger in
//     cmd/pagr is a second line of defence).

// Verified provider endpoints (Dec 2026). Tests override these via
// ConnectionOptions to point at recorded-HTTP fixtures.
const (
	DefaultOpenRouterAuthURL   = "https://openrouter.ai/auth"
	DefaultOpenRouterTokenURL  = "https://openrouter.ai/api/v1/auth/keys"
	DefaultChatGPTAuthorizeURL = "https://auth.openai.com/api/accounts/authorize"
	DefaultChatGPTTokenURL     = "https://auth.openai.com/api/accounts/oauth/token"
	DefaultChatGPTJWKSURL      = "https://auth.openai.com/.well-known/jwks.json"
	DefaultChatGPTIssuer       = "https://auth.openai.com"
)

// Flow constants from the verified provider contracts.
const (
	// OAuthPendingTTL bounds every pending authorization attempt.
	OAuthPendingTTL = 10 * time.Minute
	// OpenRouterKeyLabel is the prefilled label for keys minted via OAuth.
	OpenRouterKeyLabel = "PAGR"
	// ChatGPTDynamicClientID is the first-registration entrypoint; the
	// issued client id returned on callback is what gets saved and used
	// for exchange/refresh. The dynamic id is never persisted.
	ChatGPTDynamicClientID = "dynamic_agent_client"
	// ChatGPTAgentNameHint is sent only on first registration.
	ChatGPTAgentNameHint = "PAGR"
	// ChatGPTScopes is the complete requested scope set for plan usage.
	ChatGPTScopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	// ChatGPTRequiredScope must be present in the granted scopes,
	// otherwise plan usage was not authorized.
	ChatGPTRequiredScope = "chatgpt.tokens.use.direct"
	// ChatGPTResource is the resource indicator for token requests.
	ChatGPTResource = "https://api.openai.com/v1"

	// chatGPTOAuthProvider is the provider_oauth_states.provider value.
	chatGPTOAuthProvider    = "chatgpt"
	openRouterOAuthProvider = "openrouter"
	// chatGPTRefreshSkew refreshes slightly before expiry so a resolve
	// never hands out a token that dies mid-request.
	chatGPTRefreshSkew = time.Minute
	// chatGPTIDTokenLeeway tolerates small clock skew on exp/iat.
	chatGPTIDTokenLeeway = 30 * time.Second
	// oauthTokenTimeout bounds one token-exchange / JWKS request.
	oauthTokenTimeout = 30 * time.Second
	// maxOAuthTokenBodyBytes caps token and JWKS response bodies.
	maxOAuthTokenBodyBytes = 1 << 20
)

// OAuth flow errors. ErrOAuthStateInvalid and ErrOAuthCallbackInvalid are
// caller-visible (400 at the HTTP layer); the feature-flag error maps to
// the plan's "Coming soon" 403.
var (
	// ErrOAuthStateInvalid means the callback state was missing, wrong,
	// expired, replayed, or bound to another user/session.
	ErrOAuthStateInvalid = errors.New("providers: oauth state is invalid or expired")
	// ErrOAuthCallbackInvalid means the provider callback or token
	// response could not be accepted (missing code, missing issued
	// client id, ungranted plan scope, invalid ID token, ...). Messages
	// attached to it are fixed strings and never echo secrets.
	ErrOAuthCallbackInvalid = errors.New("providers: oauth callback could not be verified")
	// ErrChatGPTDisabled is returned when Sign in with ChatGPT is
	// started (or completed) while PAGR_CHATGPT_SIWC_ENABLED is off.
	ErrChatGPTDisabled = errors.New("providers: sign in with chatgpt is not enabled")
)

// --- PKCE / token helpers -------------------------------------------------

// randomOAuthToken returns 32 random bytes as unpadded base64url (43
// characters, inside the PKCE verifier length range of 43-128).
func randomOAuthToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("providers: generate oauth token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// pkceChallenge derives the S256 code challenge for a verifier.
func pkceChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// sha256HexToken hashes a token/state for storage and comparison.
func sha256HexToken(s string) string {
	digest := sha256.Sum256([]byte(s))
	return hex.EncodeToString(digest[:])
}

func splitScopes(scope string) []string {
	fields := strings.Fields(scope)
	if len(fields) == 0 {
		return nil
	}
	return fields
}

func hasScope(scopes []string, want string) bool {
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}

// scrubOAuthError builds an upstream_error ProviderError whose message
// has every supplied secret scrubbed out.
func scrubOAuthError(err error, secrets ...string) *ProviderError {
	msg := "oauth token request failed"
	if err != nil {
		msg = scrubString(err.Error(), secrets...)
	}
	return &ProviderError{
		Code:    ErrUpstreamError,
		Message: truncate(msg, 300),
		Err:     err,
	}
}

func (s *ConnectionService) nowTime() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *ConnectionService) oauthClient() *http.Client {
	if s.oauthHTTPClient != nil {
		return s.oauthHTTPClient
	}
	return SafeHTTPClient(s.guard)
}

// --- Pending-flow storage ---------------------------------------------------

type beginOAuthParams struct {
	Provider    string
	Verifier    string
	Nonce       string // ChatGPT only; stored hashed
	RedirectURI string // ChatGPT only
	ClientID    string // ChatGPT reauthorization issued id; "" for dynamic
}

type pendingOAuthFlow struct {
	Provider     string
	CodeVerifier string
	NonceHash    string
	RedirectURI  string
	ClientID     string
}

// beginOAuthFlow persists a new authorization attempt and returns its
// random state (the raw state appears only in the redirect to the
// provider). Expired rows are swept best-effort on each start.
func (s *ConnectionService) beginOAuthFlow(ctx context.Context, userID, sessionID pgtype.UUID, p beginOAuthParams) (string, error) {
	if err := s.requireConfigured(); err != nil {
		return "", err
	}
	if !userID.Valid {
		return "", fmt.Errorf("%w: user is required", ErrInvalidConnectionInput)
	}
	state, err := randomOAuthToken()
	if err != nil {
		return "", err
	}
	enc, nonce, keyID, err := s.cipher.EncryptString(p.Verifier)
	if err != nil {
		return "", fmt.Errorf("providers: encrypt oauth verifier: %w", err)
	}
	now := s.nowTime()
	// Best-effort sweep; a failed sweep must not block new flows (the
	// expiry check on consumption is authoritative).
	_ = s.q.DeleteExpiredProviderOAuthStates(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	arg := db.CreateProviderOAuthStateParams{
		UserID:          userID,
		SessionID:       sessionID,
		Provider:        p.Provider,
		StateHash:       sha256HexToken(state),
		CodeVerifierEnc: enc,
		VerifierNonce:   nonce,
		VerifierKeyID:   keyID,
		ExpiresAt:       pgtype.Timestamptz{Time: now.Add(OAuthPendingTTL), Valid: true},
	}
	if p.Nonce != "" {
		arg.NonceHash = pgtype.Text{String: sha256HexToken(p.Nonce), Valid: true}
	}
	if p.RedirectURI != "" {
		arg.RedirectUri = pgtype.Text{String: p.RedirectURI, Valid: true}
	}
	if p.ClientID != "" {
		arg.ClientID = pgtype.Text{String: p.ClientID, Valid: true}
	}
	if _, err := s.q.CreateProviderOAuthState(ctx, arg); err != nil {
		return "", fmt.Errorf("providers: store oauth state: %w", err)
	}
	return state, nil
}

// consumeOAuthFlow atomically redeems a pending flow by state. The row is
// deleted by hash lookup (single-use even under concurrent replay), then
// the hash is re-checked in constant time and the provider, user,
// session and expiry are verified. Any mismatch is ErrOAuthStateInvalid
// and no exchange may proceed.
func (s *ConnectionService) consumeOAuthFlow(ctx context.Context, provider string, userID, sessionID pgtype.UUID, state string) (pendingOAuthFlow, error) {
	if err := s.requireConfigured(); err != nil {
		return pendingOAuthFlow{}, err
	}
	if strings.TrimSpace(state) == "" {
		return pendingOAuthFlow{}, ErrOAuthStateInvalid
	}
	stateHash := sha256HexToken(state)
	row, err := s.q.ConsumeProviderOAuthState(ctx, stateHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return pendingOAuthFlow{}, ErrOAuthStateInvalid
	}
	if err != nil {
		return pendingOAuthFlow{}, fmt.Errorf("providers: consume oauth state: %w", err)
	}
	invalid := func() (pendingOAuthFlow, error) {
		return pendingOAuthFlow{}, ErrOAuthStateInvalid
	}
	if subtle.ConstantTimeCompare([]byte(row.StateHash), []byte(stateHash)) != 1 {
		return invalid()
	}
	if row.Provider != provider || !row.UserID.Valid || row.UserID != userID ||
		row.SessionID != sessionID || !row.ExpiresAt.Valid ||
		!row.ExpiresAt.Time.After(s.nowTime()) {
		return invalid()
	}
	verifier, err := s.cipher.DecryptString(row.VerifierKeyID, row.CodeVerifierEnc, row.VerifierNonce)
	if err != nil {
		return pendingOAuthFlow{}, fmt.Errorf("providers: decrypt oauth verifier: %w", err)
	}
	return pendingOAuthFlow{
		Provider:     row.Provider,
		CodeVerifier: verifier,
		NonceHash:    textValue(row.NonceHash),
		RedirectURI:  textValue(row.RedirectUri),
		ClientID:     textValue(row.ClientID),
	}, nil
}

// createConnectionRow encrypts a credential and stores a new
// provider_connections row, logging connection_added. Shared by the
// OAuth completions; direct API-key creation goes through Create.
func (s *ConnectionService) createConnectionRow(ctx context.Context, userID pgtype.UUID, kind ConnectionKind, adapter ProviderKind, baseURL, label string, credential []byte, meta []byte) (db.ProviderConnection, error) {
	enc, nonce, keyID, err := s.cipher.Encrypt(credential)
	if err != nil {
		return db.ProviderConnection{}, fmt.Errorf("providers: encrypt credential: %w", err)
	}
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	row, err := s.q.CreateProviderConnection(ctx, db.CreateProviderConnectionParams{
		UserID:        userID,
		Kind:          string(kind),
		Adapter:       string(adapter),
		BaseUrl:       pgtype.Text{String: baseURL, Valid: baseURL != ""},
		DefaultModel:  pgtype.Text{},
		CredentialEnc: enc,
		Nonce:         nonce,
		KeyID:         keyID,
		Label:         label,
		Meta:          meta,
		Status:        "active",
	})
	if err != nil {
		return db.ProviderConnection{}, fmt.Errorf("providers: store connection: %w", err)
	}
	_ = s.logEvent(ctx, userID, "connection_added", map[string]any{
		"connection_id": row.ID.String(),
		"kind":          row.Kind,
		"adapter":       row.Adapter,
	})
	return row, nil
}

// --- OpenRouter OAuth PKCE (AI plan 5.3) ------------------------------------

// StartOpenRouterOAuth begins the flow: it stores verifier+state for 10
// minutes and returns the OpenRouter authorization URL to redirect the
// browser to.
func (s *ConnectionService) StartOpenRouterOAuth(ctx context.Context, userID, sessionID pgtype.UUID) (string, error) {
	if err := s.requireConfigured(); err != nil {
		return "", err
	}
	callbackURL := strings.TrimSpace(s.openRouterCallbackURL)
	if callbackURL == "" {
		return "", fmt.Errorf("%w: openrouter callback URL is not configured", ErrConnectionNotConfigured)
	}
	verifier, err := randomOAuthToken()
	if err != nil {
		return "", err
	}
	state, err := s.beginOAuthFlow(ctx, userID, sessionID, beginOAuthParams{
		Provider: openRouterOAuthProvider,
		Verifier: verifier,
	})
	if err != nil {
		return "", err
	}
	u, err := url.Parse(s.openRouterAuthURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: openrouter auth URL is invalid", ErrConnectionNotConfigured)
	}
	q := u.Query()
	q.Set("callback_url", callbackURL)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	q.Set("key_label", OpenRouterKeyLabel)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// CompleteOpenRouterOAuth verifies state, exchanges the code for a
// user-controlled API key and stores it encrypted as an openrouter
// connection. The returned view is the masked client projection.
func (s *ConnectionService) CompleteOpenRouterOAuth(ctx context.Context, userID, sessionID pgtype.UUID, code, state string) (ConnectionView, error) {
	pending, err := s.consumeOAuthFlow(ctx, openRouterOAuthProvider, userID, sessionID, state)
	if err != nil {
		return ConnectionView{}, err
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return ConnectionView{}, fmt.Errorf("%w: missing authorization code", ErrOAuthCallbackInvalid)
	}
	key, err := s.exchangeOpenRouterCode(ctx, code, pending.CodeVerifier)
	if err != nil {
		return ConnectionView{}, err
	}
	if key == "" || len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
		return ConnectionView{}, fmt.Errorf("%w: provider returned an invalid key", ErrOAuthCallbackInvalid)
	}
	meta, err := json.Marshal(map[string]string{"key_hash": sha256HexToken(key)})
	if err != nil {
		return ConnectionView{}, fmt.Errorf("providers: encode connection meta: %w", err)
	}
	row, err := s.createConnectionRow(ctx, userID, ConnectionOpenRouter, KindOpenAIChat,
		OpenRouterBaseURL, defaultLabel(ConnectionOpenRouter), []byte(key), meta)
	if err != nil {
		return ConnectionView{}, err
	}
	return viewOf(row, Last4(key)), nil
}

// exchangeOpenRouterCode POSTs {code, code_verifier, code_challenge_method}
// to the key endpoint and returns the minted key. Upstream failures map
// to typed ProviderErrors (400/403 keep their status for the callback
// handler); secrets are scrubbed from every error path.
func (s *ConnectionService) exchangeOpenRouterCode(ctx context.Context, code, verifier string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthTokenTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]string{
		"code":                  code,
		"code_verifier":         verifier,
		"code_challenge_method": "S256",
	})
	if err != nil {
		return "", &ProviderError{Code: ErrUnsupportedRequest, Message: "cannot encode token exchange request", Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.openRouterTokenURL, bytes.NewReader(body))
	if err != nil {
		return "", &ProviderError{Code: ErrUpstreamError, Message: "cannot build token exchange request", Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return "", scrubOAuthError(err, code, verifier)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := readLimited(resp.Body, maxOAuthTokenBodyBytes)
	if err != nil {
		return "", scrubOAuthError(err, code, verifier)
	}
	scrubbed := scrubString(string(raw), code, verifier)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", MapHTTPError(resp.StatusCode, resp.Header.Get("Retry-After"), scrubbed)
	}
	var decoded struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", &ProviderError{Code: ErrUpstreamError, Message: "cannot decode token exchange response"}
	}
	if decoded.Key != "" {
		// Never let the key appear in later error strings from this call.
		scrubbed = scrubString(scrubbed, decoded.Key)
		_ = scrubbed
	}
	return decoded.Key, nil
}

// --- Sign in with ChatGPT (AI plan 5.2) -------------------------------------

// chatgptCredential is the encrypted token bundle stored in
// credential_enc for chatgpt_plan connections (AI plan section 9).
type chatgptCredential struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
	Scopes       []string  `json:"scopes,omitempty"`
	ClientID     string    `json:"client_id"`
}

// chatgptMeta is the non-secret projection stored in provider_connections.
// meta (AI plan section 9): issued client id, host id, scopes, expiry and
// the verified account identity. It is never returned by the HTTP layer.
type chatgptMeta struct {
	ClientID  string    `json:"client_id"`
	HostID    string    `json:"ext_agent_host_id,omitempty"`
	Scopes    []string  `json:"scopes,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	Issuer    string    `json:"issuer,omitempty"`
	Subject   string    `json:"subject,omitempty"`
	Email     string    `json:"email,omitempty"`
}

// ChatGPTCallbackInput carries the verified-provider callback parameters
// (already extracted from the redirect query by the HTTP layer).
type ChatGPTCallbackInput struct {
	Code     string
	State    string
	ClientID string // issued client id on new registration; may be "" when reauthorizing
	Scope    string // granted scopes echoed on the callback (informational)
	Error    string // provider error parameter, e.g. access_denied
}

// oauthTokenResponse is the token-endpoint response shared by the
// authorization-code exchange and the refresh grant.
type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// chatgptHostIDValue validates the deployment-persistent host id
// (PAGR_CHATGPT_HOST_ID). Accepted forms per the verified docs:
// urn:uuid:..., urn:ietf:params:oauth:jwk-thumbprint:... and did:key:...
func (s *ConnectionService) chatgptHostIDValue() (string, error) {
	id := strings.TrimSpace(s.chatgptHostID)
	if id == "" || len(id) > 512 || strings.ContainsAny(id, " \t\r\n") ||
		(!strings.HasPrefix(id, "urn:uuid:") &&
			!strings.HasPrefix(id, "urn:ietf:params:oauth:jwk-thumbprint:") &&
			!strings.HasPrefix(id, "did:key:")) {
		return "", fmt.Errorf("%w: chatgpt host id is not configured (set PAGR_CHATGPT_HOST_ID)", ErrConnectionNotConfigured)
	}
	return id, nil
}

// StartChatGPTSignIn begins a Sign in with ChatGPT attempt and returns
// the authorize URL. With no reauthorization connection it performs
// first registration (client_id=dynamic_agent_client,
// agent_name_hint=PAGR). With reauthConnectionID it reauthorizes the
// saved registration (issued client id, hints, no agent_name_hint), per
// the verified docs. While the feature flag is off it returns
// ErrChatGPTDisabled before any flow state is created.
func (s *ConnectionService) StartChatGPTSignIn(ctx context.Context, userID, sessionID, reauthConnectionID pgtype.UUID) (string, error) {
	if err := s.requireConfigured(); err != nil {
		return "", err
	}
	if !s.chatgptEnabled {
		return "", ErrChatGPTDisabled
	}
	hostID, err := s.chatgptHostIDValue()
	if err != nil {
		return "", err
	}
	redirectURI := strings.TrimSpace(s.chatgptCallbackURL)
	if redirectURI == "" {
		return "", fmt.Errorf("%w: chatgpt callback URL is not configured", ErrConnectionNotConfigured)
	}
	clientID := ChatGPTDynamicClientID
	dynamic := true
	var pendingClientID, idTokenHint, loginHint string
	if reauthConnectionID.Valid {
		row, err := s.ownedRow(ctx, userID, reauthConnectionID)
		if err != nil {
			return "", err
		}
		if ConnectionKind(row.Kind) != ConnectionChatGPTPlan {
			return "", fmt.Errorf("%w: connection is not a chatgpt connection", ErrInvalidConnectionInput)
		}
		meta := parseChatGPTMeta(row.Meta)
		if meta.ClientID == "" || meta.ClientID == ChatGPTDynamicClientID {
			return "", fmt.Errorf("%w: existing chatgpt connection has no issued client id; start a new sign-in", ErrInvalidConnectionInput)
		}
		clientID = meta.ClientID
		pendingClientID = meta.ClientID
		dynamic = false
		loginHint = meta.Email
		if bundle, err := s.decryptChatGPTBundle(row); err == nil {
			idTokenHint = bundle.IDToken
		}
	}
	verifier, err := randomOAuthToken()
	if err != nil {
		return "", err
	}
	nonce, err := randomOAuthToken()
	if err != nil {
		return "", err
	}
	state, err := s.beginOAuthFlow(ctx, userID, sessionID, beginOAuthParams{
		Provider:    chatGPTOAuthProvider,
		Verifier:    verifier,
		Nonce:       nonce,
		RedirectURI: redirectURI,
		ClientID:    pendingClientID,
	})
	if err != nil {
		return "", err
	}
	u, err := url.Parse(s.chatgptAuthorizeURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: chatgpt authorize URL is invalid", ErrConnectionNotConfigured)
	}
	q := u.Query()
	q.Set("client_id", clientID)
	if dynamic {
		q.Set("agent_name_hint", ChatGPTAgentNameHint)
	}
	q.Set("ext_agent_host_id", hostID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", ChatGPTScopes)
	q.Set("resource", ChatGPTResource)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", pkceChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	if idTokenHint != "" {
		q.Set("id_token_hint", idTokenHint)
	}
	if loginHint != "" {
		q.Set("login_hint", loginHint)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// CompleteChatGPTSignIn verifies state, handles provider errors, resolves
// the issued client id, exchanges the code, validates the ID token and
// the granted plan scope, then stores (or updates, per issued client id)
// the encrypted token bundle. No connection is stored when plan usage was
// not granted: a valid ID token alone does not authorize plan usage.
func (s *ConnectionService) CompleteChatGPTSignIn(ctx context.Context, userID, sessionID pgtype.UUID, in ChatGPTCallbackInput) (ConnectionView, error) {
	if err := s.requireConfigured(); err != nil {
		return ConnectionView{}, err
	}
	if !s.chatgptEnabled {
		return ConnectionView{}, ErrChatGPTDisabled
	}
	pending, err := s.consumeOAuthFlow(ctx, chatGPTOAuthProvider, userID, sessionID, in.State)
	if err != nil {
		return ConnectionView{}, err
	}
	if strings.TrimSpace(in.Error) != "" {
		return ConnectionView{}, fmt.Errorf("%w: provider returned an authorization error", ErrOAuthCallbackInvalid)
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return ConnectionView{}, fmt.Errorf("%w: missing authorization code", ErrOAuthCallbackInvalid)
	}
	issuedClientID, err := resolveChatGPTIssuedClientID(pending.ClientID, strings.TrimSpace(in.ClientID))
	if err != nil {
		return ConnectionView{}, err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("code_verifier", pending.CodeVerifier)
	form.Set("redirect_uri", pending.RedirectURI)
	form.Set("client_id", issuedClientID)
	form.Set("resource", ChatGPTResource)
	tok, err := s.postChatGPTTokenForm(ctx, form, code, pending.CodeVerifier)
	if err != nil {
		return ConnectionView{}, err
	}
	if tok.RefreshToken == "" {
		return ConnectionView{}, fmt.Errorf("%w: token response did not include a refresh token", ErrOAuthCallbackInvalid)
	}
	if tok.IDToken == "" {
		return ConnectionView{}, fmt.Errorf("%w: token response did not include an id token", ErrOAuthCallbackInvalid)
	}
	scopes := splitScopes(tok.Scope)
	if !hasScope(scopes, ChatGPTRequiredScope) {
		return ConnectionView{}, fmt.Errorf("%w: chatgpt plan usage was not granted", ErrOAuthCallbackInvalid)
	}
	claims, err := s.validateChatGPTIDToken(ctx, tok.IDToken, issuedClientID, pending.NonceHash)
	if err != nil {
		return ConnectionView{}, err
	}
	hostID, herr := s.chatgptHostIDValue()
	if herr != nil {
		hostID = strings.TrimSpace(s.chatgptHostID)
	}
	bundle := chatgptCredential{
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		IDToken:      tok.IDToken,
		TokenType:    firstNonEmpty(tok.TokenType, "Bearer"),
		ExpiresAt:    s.tokenExpiry(tok.ExpiresIn),
		Scopes:       scopes,
		ClientID:     issuedClientID,
	}
	meta := chatgptMeta{
		ClientID:  issuedClientID,
		HostID:    hostID,
		Scopes:    scopes,
		ExpiresAt: bundle.ExpiresAt,
		Issuer:    claims.Issuer,
		Subject:   claims.Subject,
		Email:     claims.Email,
	}
	row, err := s.storeChatGPTConnection(ctx, userID, bundle, meta)
	if err != nil {
		return ConnectionView{}, err
	}
	return viewOf(row, ""), nil
}

// resolveChatGPTIssuedClientID applies the verified callback rules: a new
// registration must return an issued id (never dynamic_agent_client); a
// reauthorization may omit it (the pending one stands) but must not
// substitute a different registration.
func resolveChatGPTIssuedClientID(pendingClientID, callbackClientID string) (string, error) {
	if pendingClientID != "" {
		if callbackClientID != "" && callbackClientID != pendingClientID {
			return "", fmt.Errorf("%w: callback client id does not match the pending registration", ErrOAuthCallbackInvalid)
		}
		return pendingClientID, nil
	}
	if callbackClientID == "" || callbackClientID == ChatGPTDynamicClientID {
		return "", fmt.Errorf("%w: registration callback did not return an issued client id", ErrOAuthCallbackInvalid)
	}
	return callbackClientID, nil
}

func (s *ConnectionService) tokenExpiry(expiresInSeconds int64) time.Time {
	if expiresInSeconds <= 0 {
		expiresInSeconds = 3600
	}
	return s.nowTime().Add(time.Duration(expiresInSeconds) * time.Second)
}

// postChatGPTTokenForm posts a form-encoded grant to the OpenAI token
// endpoint (public client: no secret, no partner API key) and decodes
// the token response. All supplied secrets are scrubbed from errors.
func (s *ConnectionService) postChatGPTTokenForm(ctx context.Context, form url.Values, secrets ...string) (*oauthTokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthTokenTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.chatgptTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, &ProviderError{Code: ErrUpstreamError, Message: "cannot build token request", Err: err}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return nil, scrubOAuthError(err, secrets...)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := readLimited(resp.Body, maxOAuthTokenBodyBytes)
	if err != nil {
		return nil, scrubOAuthError(err, secrets...)
	}
	scrubbed := scrubString(string(raw), secrets...)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		pe := MapHTTPError(resp.StatusCode, resp.Header.Get("Retry-After"), scrubbed)
		// OAuth error bodies use error/error_description rather than
		// message; surface the scrubbed description when present.
		var oauthErr struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		if json.Unmarshal(raw, &oauthErr) == nil && oauthErr.ErrorDescription != "" {
			pe.Message = truncate(scrubString(oauthErr.ErrorDescription, secrets...), 300)
		}
		return nil, pe
	}
	var tok oauthTokenResponse
	if err := json.Unmarshal(raw, &tok); err != nil {
		return nil, &ProviderError{Code: ErrUpstreamError, Message: "cannot decode token response"}
	}
	if tok.AccessToken == "" {
		return nil, &ProviderError{Code: ErrUpstreamError, Message: "token endpoint returned no access token"}
	}
	return &tok, nil
}

// --- ChatGPT credential storage and refresh (AI plan 5.2.1, 6) --------------

func (s *ConnectionService) decryptChatGPTBundle(row db.ProviderConnection) (chatgptCredential, error) {
	plain, err := s.cipher.Decrypt(row.KeyID, row.CredentialEnc, row.Nonce)
	if err != nil {
		return chatgptCredential{}, fmt.Errorf("providers: decrypt chatgpt credential: %w", err)
	}
	var bundle chatgptCredential
	if err := json.Unmarshal(plain, &bundle); err != nil {
		return chatgptCredential{}, fmt.Errorf("providers: decode chatgpt credential bundle: %w", err)
	}
	return bundle, nil
}

func parseChatGPTMeta(raw []byte) chatgptMeta {
	var meta chatgptMeta
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &meta)
	}
	return meta
}

func marshalChatGPTMeta(meta chatgptMeta) ([]byte, error) {
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("providers: encode chatgpt meta: %w", err)
	}
	return raw, nil
}

// findChatGPTConnectionByClientID returns the user's existing chatgpt_plan
// connection bound to an issued client id (one record per issued id).
func (s *ConnectionService) findChatGPTConnectionByClientID(ctx context.Context, userID pgtype.UUID, clientID string) (db.ProviderConnection, bool, error) {
	rows, err := s.q.ListProviderConnectionsByUser(ctx, userID)
	if err != nil {
		return db.ProviderConnection{}, false, fmt.Errorf("providers: list connections: %w", err)
	}
	for _, row := range rows {
		if ConnectionKind(row.Kind) != ConnectionChatGPTPlan {
			continue
		}
		if parseChatGPTMeta(row.Meta).ClientID == clientID {
			return row, true, nil
		}
	}
	return db.ProviderConnection{}, false, nil
}

// storeChatGPTConnection writes the token bundle, creating a connection
// or updating the existing registration for the same issued client id.
func (s *ConnectionService) storeChatGPTConnection(ctx context.Context, userID pgtype.UUID, bundle chatgptCredential, meta chatgptMeta) (db.ProviderConnection, error) {
	bundleRaw, err := json.Marshal(bundle)
	if err != nil {
		return db.ProviderConnection{}, fmt.Errorf("providers: encode chatgpt credential: %w", err)
	}
	metaRaw, err := marshalChatGPTMeta(meta)
	if err != nil {
		return db.ProviderConnection{}, err
	}
	if existing, found, err := s.findChatGPTConnectionByClientID(ctx, userID, bundle.ClientID); err != nil {
		return db.ProviderConnection{}, err
	} else if found {
		return s.updateChatGPTConnection(ctx, existing, bundleRaw, metaRaw)
	}
	return s.createConnectionRow(ctx, userID, ConnectionChatGPTPlan, KindOpenAIResponses,
		OpenAIBaseURL, "ChatGPT", bundleRaw, metaRaw)
}

// updateChatGPTConnection replaces the credential and meta of an existing
// chatgpt_plan row (used by reauthorization and by token refresh).
func (s *ConnectionService) updateChatGPTConnection(ctx context.Context, existing db.ProviderConnection, bundleRaw, metaRaw []byte) (db.ProviderConnection, error) {
	enc, nonce, keyID, err := s.cipher.Encrypt(bundleRaw)
	if err != nil {
		return db.ProviderConnection{}, fmt.Errorf("providers: encrypt credential: %w", err)
	}
	row, err := s.q.UpdateProviderConnection(ctx, db.UpdateProviderConnectionParams{
		ID:            existing.ID,
		Kind:          existing.Kind,
		Adapter:       existing.Adapter,
		BaseUrl:       existing.BaseUrl,
		DefaultModel:  existing.DefaultModel,
		CredentialEnc: enc,
		Nonce:         nonce,
		KeyID:         keyID,
		Label:         existing.Label,
		Meta:          metaRaw,
		Status:        "active",
	})
	if err != nil {
		return db.ProviderConnection{}, fmt.Errorf("providers: update connection: %w", err)
	}
	return row, nil
}

func (s *ConnectionService) chatGPTAccessFresh(bundle chatgptCredential) bool {
	return !bundle.ExpiresAt.IsZero() && bundle.ExpiresAt.After(s.nowTime().Add(chatGPTRefreshSkew))
}

func (s *ConnectionService) chatGPTRefreshLock(id pgtype.UUID) *sync.Mutex {
	v, _ := s.refreshLocks.LoadOrStore(id.String(), &sync.Mutex{})
	return v.(*sync.Mutex)
}

// refreshChatGPTBundle exchanges the refresh token for a new token set.
// The rotated refresh token replaces the old one; when the endpoint
// omits a field the previous value is retained.
func (s *ConnectionService) refreshChatGPTBundle(ctx context.Context, bundle chatgptCredential) (chatgptCredential, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", bundle.ClientID)
	form.Set("refresh_token", bundle.RefreshToken)
	form.Set("resource", ChatGPTResource)
	// No scope parameter: omitting it retains the original grant.
	tok, err := s.postChatGPTTokenForm(ctx, form, bundle.RefreshToken, bundle.AccessToken)
	if err != nil {
		return chatgptCredential{}, err
	}
	out := bundle
	out.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		out.RefreshToken = tok.RefreshToken
	}
	if tok.IDToken != "" {
		out.IDToken = tok.IDToken
	}
	if tok.TokenType != "" {
		out.TokenType = tok.TokenType
	}
	out.ExpiresAt = s.tokenExpiry(tok.ExpiresIn)
	if tok.Scope != "" {
		scopes := splitScopes(tok.Scope)
		if !hasScope(scopes, ChatGPTRequiredScope) {
			return chatgptCredential{}, &ProviderError{
				Code:    ErrAuthFailed,
				Message: "chatgpt plan usage is no longer granted; reconnect",
			}
		}
		out.Scopes = scopes
	}
	return out, nil
}

func (s *ConnectionService) markNeedsReconnect(ctx context.Context, id pgtype.UUID) {
	_, _ = s.q.UpdateProviderConnectionStatus(ctx, db.UpdateProviderConnectionStatusParams{
		ID: id, Status: "needs_reconnect",
	})
}

// resolveChatGPT turns a chatgpt_plan row into a ready provider. A fresh
// access token is used directly; an expired one is refreshed under the
// per-connection lock (re-loading and re-checking inside the lock so
// concurrent resolves spend the rotating refresh token once), the
// rotated bundle is re-encrypted and stored, and any refresh failure
// marks the connection needs_reconnect and fails with auth_failed.
func (s *ConnectionService) resolveChatGPT(ctx context.Context, userID pgtype.UUID, row db.ProviderConnection) (Provider, ConnectionView, error) {
	bundle, err := s.decryptChatGPTBundle(row)
	if err != nil {
		return nil, ConnectionView{}, err
	}
	if bundle.AccessToken == "" {
		s.markNeedsReconnect(ctx, row.ID)
		return nil, ConnectionView{}, &ProviderError{
			Code:    ErrAuthFailed,
			Message: "chatgpt connection has no usable access token; reconnect",
		}
	}
	if !s.chatGPTAccessFresh(bundle) {
		lock := s.chatGPTRefreshLock(row.ID)
		lock.Lock()
		defer lock.Unlock()
		// Re-load owned state inside the lock: a concurrent resolve
		// may already have refreshed and rotated the bundle.
		freshRow, err := s.ownedRow(ctx, userID, row.ID)
		if err != nil {
			return nil, ConnectionView{}, err
		}
		if freshRow.Status == "disabled" {
			return nil, ConnectionView{}, &ProviderError{
				Code:    ErrUnsupportedRequest,
				Message: "connection is disabled",
			}
		}
		bundle, err = s.decryptChatGPTBundle(freshRow)
		if err != nil {
			return nil, ConnectionView{}, err
		}
		row = freshRow
		if !s.chatGPTAccessFresh(bundle) {
			if bundle.RefreshToken == "" || bundle.ClientID == "" || bundle.ClientID == ChatGPTDynamicClientID {
				s.markNeedsReconnect(ctx, row.ID)
				return nil, ConnectionView{}, &ProviderError{
					Code:    ErrAuthFailed,
					Message: "chatgpt connection cannot be refreshed; reconnect",
				}
			}
			refreshed, err := s.refreshChatGPTBundle(ctx, bundle)
			if err != nil {
				s.markNeedsReconnect(ctx, row.ID)
				if s.logger != nil {
					s.logger.WarnContext(ctx, "chatgpt token refresh failed; connection needs reconnect",
						"connection_id", row.ID.String(), "error_code", string(CodeOf(err)))
				}
				return nil, ConnectionView{}, &ProviderError{
					Code:    ErrAuthFailed,
					Message: "chatgpt access token could not be refreshed; reconnect",
					Err:     err,
				}
			}
			bundleRaw, err := json.Marshal(refreshed)
			if err != nil {
				return nil, ConnectionView{}, fmt.Errorf("providers: encode refreshed credential: %w", err)
			}
			meta := parseChatGPTMeta(row.Meta)
			meta.ClientID = refreshed.ClientID
			if meta.HostID == "" {
				meta.HostID = strings.TrimSpace(s.chatgptHostID)
			}
			meta.Scopes = refreshed.Scopes
			meta.ExpiresAt = refreshed.ExpiresAt
			metaRaw, err := marshalChatGPTMeta(meta)
			if err != nil {
				return nil, ConnectionView{}, err
			}
			updated, err := s.updateChatGPTConnection(ctx, row, bundleRaw, metaRaw)
			if err != nil {
				return nil, ConnectionView{}, err
			}
			row = updated
			bundle = refreshed
		}
	}
	cfg := Config{
		Kind:         ProviderKind(row.Adapter),
		APIKey:       bundle.AccessToken,
		DefaultModel: textValue(row.DefaultModel),
	}
	if row.BaseUrl.Valid {
		cfg.BaseURL = row.BaseUrl.String
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = OpenAIBaseURL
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
	return tracked, viewOf(row, ""), nil
}

// --- OpenAI ID token validation (JWKS, RS256) --------------------------------

type idTokenClaims struct {
	Issuer  string
	Subject string
	Email   string
	Nonce   string
}

// validateChatGPTIDToken verifies the ID token signature against
// OpenAI's published JWKS and checks issuer, audience (the issued
// client id), expiry, nonce and subject.
func (s *ConnectionService) validateChatGPTIDToken(ctx context.Context, idToken, expectedClientID, pendingNonceHash string) (*idTokenClaims, error) {
	invalid := func(msg string) error {
		return fmt.Errorf("%w: %s", ErrOAuthCallbackInvalid, msg)
	}
	header, claims, signingInput, signature, err := parseIDToken(idToken)
	if err != nil {
		return nil, invalid("id token is malformed")
	}
	if header.Alg != "RS256" || header.Kid == "" {
		return nil, invalid("id token header is not RS256")
	}
	pub, err := s.fetchChatGPTJWK(ctx, header.Kid)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(signingInput))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], signature); err != nil {
		return nil, invalid("id token signature is invalid")
	}
	now := s.nowTime()
	if claims.Issuer != s.chatgptIssuer {
		return nil, invalid("id token issuer is invalid")
	}
	if !audienceContains(claims.Audience, expectedClientID) {
		return nil, invalid("id token audience is invalid")
	}
	if claims.ExpiresAt == 0 || now.Unix() > claims.ExpiresAt+int64(chatGPTIDTokenLeeway/time.Second) {
		return nil, invalid("id token is expired")
	}
	if claims.IssuedAt > now.Unix()+int64(chatGPTIDTokenLeeway/time.Second) {
		return nil, invalid("id token was issued in the future")
	}
	if claims.Subject == "" {
		return nil, invalid("id token has no subject")
	}
	if pendingNonceHash != "" {
		if claims.Nonce == "" ||
			subtle.ConstantTimeCompare([]byte(sha256HexToken(claims.Nonce)), []byte(pendingNonceHash)) != 1 {
			return nil, invalid("id token nonce does not match")
		}
	}
	return &idTokenClaims{
		Issuer:  claims.Issuer,
		Subject: claims.Subject,
		Email:   claims.Email,
		Nonce:   claims.Nonce,
	}, nil
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type jwtClaims struct {
	Issuer    string          `json:"iss"`
	Subject   string          `json:"sub"`
	Audience  json.RawMessage `json:"aud"`
	ExpiresAt int64           `json:"exp"`
	IssuedAt  int64           `json:"iat"`
	Nonce     string          `json:"nonce"`
	Email     string          `json:"email"`
}

func decodeSegment(segment string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(segment); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(segment)
}

func parseIDToken(token string) (jwtHeader, jwtClaims, string, []byte, error) {
	var header jwtHeader
	var claims jwtClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return header, claims, "", nil, errors.New("providers: id token must have three segments")
	}
	headerRaw, err := decodeSegment(parts[0])
	if err != nil {
		return header, claims, "", nil, err
	}
	if err := json.Unmarshal(headerRaw, &header); err != nil {
		return header, claims, "", nil, err
	}
	claimsRaw, err := decodeSegment(parts[1])
	if err != nil {
		return header, claims, "", nil, err
	}
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		return header, claims, "", nil, err
	}
	signature, err := decodeSegment(parts[2])
	if err != nil {
		return header, claims, "", nil, err
	}
	return header, claims, parts[0] + "." + parts[1], signature, nil
}

func audienceContains(raw json.RawMessage, want string) bool {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return single == want
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		for _, aud := range many {
			if aud == want {
				return true
			}
		}
	}
	return false
}

type jwk struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// fetchChatGPTJWK retrieves OpenAI's JWKS and returns the RSA public key
// for kid. Keys are fetched per validation (the login-time cost is
// negligible) so key rotation is never masked by a stale cache.
func (s *ConnectionService) fetchChatGPTJWK(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, oauthTokenTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.chatgptJWKSURL, nil)
	if err != nil {
		return nil, &ProviderError{Code: ErrUpstreamError, Message: "cannot build JWKS request", Err: err}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return nil, scrubOAuthError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := readLimited(resp.Body, maxOAuthTokenBodyBytes)
	if err != nil {
		return nil, scrubOAuthError(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, MapHTTPError(resp.StatusCode, resp.Header.Get("Retry-After"), scrubString(string(raw)))
	}
	var doc struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, &ProviderError{Code: ErrUpstreamError, Message: "cannot decode JWKS"}
	}
	for _, key := range doc.Keys {
		if key.Kid != kid || (key.Kty != "" && key.Kty != "RSA") {
			continue
		}
		pub, err := rsaPublicKeyFromJWK(key)
		if err != nil {
			return nil, fmt.Errorf("%w: jwks key for id token is unusable", ErrOAuthCallbackInvalid)
		}
		return pub, nil
	}
	return nil, fmt.Errorf("%w: no JWKS key matches the id token", ErrOAuthCallbackInvalid)
}

func rsaPublicKeyFromJWK(key jwk) (*rsa.PublicKey, error) {
	nBytes, err := decodeSegment(key.N)
	if err != nil {
		return nil, err
	}
	eBytes, err := decodeSegment(key.E)
	if err != nil {
		return nil, err
	}
	n := new(big.Int).SetBytes(nBytes)
	eBig := new(big.Int).SetBytes(eBytes)
	if n.Sign() <= 0 || !eBig.IsInt64() {
		return nil, errors.New("providers: invalid RSA JWK parameters")
	}
	e := eBig.Int64()
	if e < 3 || e > 1<<31-1 {
		return nil, errors.New("providers: invalid RSA JWK exponent")
	}
	return &rsa.PublicKey{N: n, E: int(e)}, nil
}
