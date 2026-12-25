// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

func oauthSessionID() pgtype.UUID { return testUUID(42) }

func newOAuthTestService(t *testing.T, opts ConnectionOptions) (*ConnectionService, *fakeConnectionQuerier, *Keyring) {
	t.Helper()
	ring, err := NewSingleKeyCipher(testMasterKey())
	require.NoError(t, err)
	fake := newFakeConnectionQuerier()
	if opts.Guard == nil {
		opts.Guard = &SSRFGuard{AllowPrivate: true, AllowHTTPToLoopback: true}
	}
	return NewConnectionService(fake, ring, opts), fake, ring
}

func singlePendingRow(t *testing.T, fake *fakeConnectionQuerier) db.ProviderOauthState {
	t.Helper()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	require.Len(t, fake.oauthRows, 1)
	for _, row := range fake.oauthRows {
		return row
	}
	return db.ProviderOauthState{}
}

func pendingVerifier(t *testing.T, ring *Keyring, fake *fakeConnectionQuerier) string {
	t.Helper()
	row := singlePendingRow(t, fake)
	verifier, err := ring.DecryptString(row.VerifierKeyID, row.CodeVerifierEnc, row.VerifierNonce)
	require.NoError(t, err)
	return verifier
}

func parseOAuthURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}

func TestPKCEChallengeRFC7636Vector(t *testing.T) {
	// RFC 7636 appendix B test vector.
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	assert.Equal(t, "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", pkceChallenge(verifier))
	v, err := randomOAuthToken()
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(v), 43)
	assert.LessOrEqual(t, len(v), 128)
}

func TestOpenRouterStartStoresVerifierAndRedirects(t *testing.T) {
	svc, fake, ring := newOAuthTestService(t, ConnectionOptions{
		OpenRouterCallbackURL: "http://localhost:5173/settings/connections/openrouter",
	})
	ctx := context.Background()
	user := testUUID(1)
	raw, err := svc.StartOpenRouterOAuth(ctx, user, oauthSessionID())
	require.NoError(t, err)
	u := parseOAuthURL(t, raw)
	assert.Equal(t, "openrouter.ai", u.Host)
	assert.Equal(t, "/auth", u.Path)
	q := u.Query()
	assert.Equal(t, "http://localhost:5173/settings/connections/openrouter", q.Get("callback_url"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.Equal(t, "PAGR", q.Get("key_label"))
	assert.NotEmpty(t, q.Get("state"))

	row := singlePendingRow(t, fake)
	assert.Equal(t, "openrouter", row.Provider)
	assert.Equal(t, user, row.UserID)
	assert.Equal(t, oauthSessionID(), row.SessionID)
	assert.Equal(t, sha256HexToken(q.Get("state")), row.StateHash)
	assert.NotContains(t, row.StateHash, q.Get("state"))
	// Raw verifier never appears in the redirect URL, only its challenge.
	verifier := pendingVerifier(t, ring, fake)
	assert.Equal(t, pkceChallenge(verifier), q.Get("code_challenge"))
	assert.NotContains(t, raw, verifier)
	// Ten-minute expiry.
	assert.True(t, row.ExpiresAt.Time.After(time.Now().Add(9*time.Minute)))
	assert.True(t, row.ExpiresAt.Time.Before(time.Now().Add(11*time.Minute)))
}

func TestOpenRouterCompleteExchangesAndStoresKey(t *testing.T) {
	var mu sync.Mutex
	var gotBody map[string]string
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		var body map[string]string
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		gotBody = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"key":"sk-or-secret-1234"}`))
	}))
	defer upstream.Close()

	svc, fake, ring := newOAuthTestService(t, ConnectionOptions{
		OpenRouterCallbackURL: "http://localhost:5173/settings/connections/openrouter",
		OpenRouterAuthURL:     upstream.URL + "/auth",
		OpenRouterTokenURL:    upstream.URL + "/api/v1/auth/keys",
		OAuthHTTPClient:       upstream.Client(),
	})
	ctx := context.Background()
	user := testUUID(2)
	raw, err := svc.StartOpenRouterOAuth(ctx, user, oauthSessionID())
	require.NoError(t, err)
	state := parseOAuthURL(t, raw).Query().Get("state")
	verifier := pendingVerifier(t, ring, fake)

	view, err := svc.CompleteOpenRouterOAuth(ctx, user, oauthSessionID(), "auth-code-xyz", state)
	require.NoError(t, err)
	assert.Equal(t, "openrouter", view.Kind)
	assert.Equal(t, "openai_chat", view.Adapter)
	assert.Equal(t, OpenRouterBaseURL, view.BaseURL)
	assert.Equal(t, "1234", view.CredentialLast4)
	assert.Equal(t, int32(1), hits.Load())

	mu.Lock()
	assert.Equal(t, "auth-code-xyz", gotBody["code"])
	assert.Equal(t, verifier, gotBody["code_verifier"])
	assert.Equal(t, "S256", gotBody["code_challenge_method"])
	mu.Unlock()

	fake.mu.Lock()
	require.Len(t, fake.rows, 1)
	var row db.ProviderConnection
	for _, r := range fake.rows {
		row = r
	}
	// Pending state consumed (single-use).
	assert.Empty(t, fake.oauthRows)
	fake.mu.Unlock()
	plain, err := ring.DecryptString(row.KeyID, row.CredentialEnc, row.Nonce)
	require.NoError(t, err)
	assert.Equal(t, "sk-or-secret-1234", plain)
	assert.Contains(t, string(row.Meta), sha256HexToken("sk-or-secret-1234"))
	assert.NotContains(t, string(row.Meta), "sk-or-secret-1234")
	assert.Contains(t, fake.eventTypes(), "connection_added")
	for _, payload := range fake.eventPayloads("connection_added") {
		assert.NotContains(t, payload, "sk-or-secret-1234")
		assert.NotContains(t, payload, "auth-code-xyz")
	}

	// Replay of the same state is rejected without another exchange.
	_, err = svc.CompleteOpenRouterOAuth(ctx, user, oauthSessionID(), "auth-code-xyz", state)
	assert.True(t, errors.Is(err, ErrOAuthStateInvalid))
	assert.Equal(t, int32(1), hits.Load())
}

func TestOpenRouterStateMismatchAndExpiryRejected(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"key":"sk-or-secret-1234"}`))
	}))
	defer upstream.Close()
	svc, fake, _ := newOAuthTestService(t, ConnectionOptions{
		OpenRouterCallbackURL: "http://localhost:5173/settings/connections/openrouter",
		OpenRouterAuthURL:     upstream.URL + "/auth",
		OpenRouterTokenURL:    upstream.URL + "/api/v1/auth/keys",
		OAuthHTTPClient:       upstream.Client(),
	})
	ctx := context.Background()
	user := testUUID(3)
	raw, err := svc.StartOpenRouterOAuth(ctx, user, oauthSessionID())
	require.NoError(t, err)
	state := parseOAuthURL(t, raw).Query().Get("state")

	// Wrong state and wrong session are rejected; the genuine pending
	// flow survives a wrong-state probe (lookup is by hash).
	_, err = svc.CompleteOpenRouterOAuth(ctx, user, oauthSessionID(), "code-1", "not-the-state")
	assert.True(t, errors.Is(err, ErrOAuthStateInvalid))
	_, err = svc.CompleteOpenRouterOAuth(ctx, user, testUUID(43), "code-1", state)
	assert.True(t, errors.Is(err, ErrOAuthStateInvalid), "foreign session must not redeem state")
	assert.Equal(t, int32(0), hits.Load())

	// Expire the pending row, then even the correct state is rejected.
	fake.mu.Lock()
	for hash, row := range fake.oauthRows {
		row.ExpiresAt = pgtype.Timestamptz{Time: time.Now().Add(-time.Minute), Valid: true}
		fake.oauthRows[hash] = row
	}
	fake.mu.Unlock()
	_, err = svc.CompleteOpenRouterOAuth(ctx, user, oauthSessionID(), "code-1", state)
	assert.True(t, errors.Is(err, ErrOAuthStateInvalid))
	assert.Equal(t, int32(0), hits.Load())
}

func TestOpenRouterExchangeFailureScrubsSecrets(t *testing.T) {
	const code = "code-secret-abcdef"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		// Upstream echoes the code back; it must be scrubbed.
		_, _ = fmt.Fprintf(w, `{"message":"invalid code %s"}`, code)
	}))
	defer upstream.Close()
	svc, fake, ring := newOAuthTestService(t, ConnectionOptions{
		OpenRouterCallbackURL: "http://localhost:5173/settings/connections/openrouter",
		OpenRouterAuthURL:     upstream.URL + "/auth",
		OpenRouterTokenURL:    upstream.URL + "/api/v1/auth/keys",
		OAuthHTTPClient:       upstream.Client(),
	})
	ctx := context.Background()
	user := testUUID(4)
	raw, err := svc.StartOpenRouterOAuth(ctx, user, oauthSessionID())
	require.NoError(t, err)
	state := parseOAuthURL(t, raw).Query().Get("state")
	verifier := pendingVerifier(t, ring, fake)

	_, err = svc.CompleteOpenRouterOAuth(ctx, user, oauthSessionID(), code, state)
	require.Error(t, err)
	assert.Equal(t, 403, statusCodeOf(err))
	assert.NotContains(t, err.Error(), code)
	assert.NotContains(t, err.Error(), verifier)
	fake.mu.Lock()
	assert.Empty(t, fake.rows)
	fake.mu.Unlock()
}

func statusCodeOf(err error) int {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.StatusCode
	}
	return 0
}

// --- ChatGPT fixtures ---------------------------------------------------------

func makeIDToken(key *rsa.PrivateKey, kid string, claims map[string]any) string {
	header := map[string]any{"alg": "RS256", "typ": "JWT", "kid": kid}
	h, err := json.Marshal(header)
	if err != nil {
		panic(err)
	}
	p, err := json.Marshal(claims)
	if err != nil {
		panic(err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func jwksBody(t *testing.T, pub *rsa.PublicKey, kid string) string {
	t.Helper()
	eBytes := []byte{byte(pub.E >> 16), byte(pub.E >> 8), byte(pub.E)}
	// Trim leading zero bytes while keeping the big-endian integer.
	for len(eBytes) > 1 && eBytes[0] == 0 {
		eBytes = eBytes[1:]
	}
	doc := map[string]any{"keys": []map[string]any{{
		"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(eBytes),
	}}}
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(raw)
}

type chatGPTFixture struct {
	server    *httptest.Server
	key       *rsa.PrivateKey
	kid       string
	jwks      string
	nonce     string // set by the test from the authorize URL before completion
	token     func(form url.Values) (int, map[string]any)
	mu        sync.Mutex
	forms     []url.Values
	tokenHits atomic.Int32
}

func newChatGPTFixture(t *testing.T, token func(form url.Values) (int, map[string]any)) *chatGPTFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	f := &chatGPTFixture{key: key, kid: "test-key-1", token: token, jwks: jwksBody(t, &key.PublicKey, "test-key-1")}
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenHits.Add(1)
		_ = r.ParseForm()
		f.mu.Lock()
		f.forms = append(f.forms, r.Form)
		f.mu.Unlock()
		status, payload := f.token(r.Form)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(payload)
	})
	mux.HandleFunc("/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(f.jwks))
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *chatGPTFixture) options(enabled bool) ConnectionOptions {
	return ConnectionOptions{
		ChatGPTEnabled:      enabled,
		ChatGPTCallbackURL:  "http://127.0.0.1:1455/auth/callback",
		ChatGPTHostID:       "urn:uuid:123e4567-e89b-12d3-a456-426614174000",
		ChatGPTAuthorizeURL: f.server.URL + "/authorize",
		ChatGPTTokenURL:     f.server.URL + "/oauth/token",
		ChatGPTJWKSURL:      f.server.URL + "/jwks.json",
		OAuthHTTPClient:     f.server.Client(),
	}
}

func (f *chatGPTFixture) lastForm() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.forms) == 0 {
		return nil
	}
	return f.forms[len(f.forms)-1]
}

func chatGPTClaims(nonce, clientID string) map[string]any {
	now := time.Now()
	return map[string]any{
		"iss":   DefaultChatGPTIssuer,
		"aud":   clientID,
		"sub":   "user-sub-1",
		"email": "gpt@example.com",
		"exp":   now.Add(time.Hour).Unix(),
		"iat":   now.Unix(),
		"nonce": nonce,
	}
}

func TestChatGPTDisabledFlagBlocksFlow(t *testing.T) {
	svc, fake, _ := newOAuthTestService(t, ConnectionOptions{})
	ctx := context.Background()
	user := testUUID(5)
	_, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), pgtype.UUID{})
	assert.True(t, errors.Is(err, ErrChatGPTDisabled))
	_, err = svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{Code: "c", State: "s"})
	assert.True(t, errors.Is(err, ErrChatGPTDisabled))
	fake.mu.Lock()
	assert.Empty(t, fake.oauthRows, "no partial flow may be created while disabled")
	fake.mu.Unlock()
}

func TestChatGPTStartDynamicRegistration(t *testing.T) {
	f := newChatGPTFixture(t, func(url.Values) (int, map[string]any) { return 500, nil })
	svc, fake, ring := newOAuthTestService(t, f.options(true))
	ctx := context.Background()
	user := testUUID(6)
	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), pgtype.UUID{})
	require.NoError(t, err)
	u := parseOAuthURL(t, raw)
	assert.Equal(t, "/authorize", u.Path)
	q := u.Query()
	assert.Equal(t, "dynamic_agent_client", q.Get("client_id"))
	assert.Equal(t, "PAGR", q.Get("agent_name_hint"))
	assert.Equal(t, "urn:uuid:123e4567-e89b-12d3-a456-426614174000", q.Get("ext_agent_host_id"))
	assert.Equal(t, "code", q.Get("response_type"))
	assert.Equal(t, ChatGPTScopes, q.Get("scope"))
	assert.Equal(t, "https://api.openai.com/v1", q.Get("resource"))
	assert.Equal(t, "http://127.0.0.1:1455/auth/callback", q.Get("redirect_uri"))
	assert.Equal(t, "S256", q.Get("code_challenge_method"))
	assert.NotEmpty(t, q.Get("state"))
	assert.NotEmpty(t, q.Get("nonce"))
	verifier := pendingVerifier(t, ring, fake)
	assert.Equal(t, pkceChallenge(verifier), q.Get("code_challenge"))
	row := singlePendingRow(t, fake)
	assert.Equal(t, "chatgpt", row.Provider)
	assert.False(t, row.ClientID.Valid, "dynamic registration stores no client id")
	assert.Equal(t, sha256HexToken(q.Get("nonce")), row.NonceHash.String)
}

func TestChatGPTCompleteSuccessStoresBundle(t *testing.T) {
	const issued = "oaiapp_test123"
	var fixture *chatGPTFixture
	fixture = newChatGPTFixture(t, func(form url.Values) (int, map[string]any) {
		// The ID token is minted with fixture.nonce, which the test
		// sets from the authorize URL before calling back.
		return 200, map[string]any{
			"access_token":  "access-token-1",
			"refresh_token": "refresh-token-1",
			"id_token":      makeIDToken(fixture.key, fixture.kid, chatGPTClaims(fixture.nonce, issued)),
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct",
		}
	})
	svc, fake, ring := newOAuthTestService(t, fixture.options(true))
	ctx := context.Background()
	user := testUUID(7)
	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), pgtype.UUID{})
	require.NoError(t, err)
	u := parseOAuthURL(t, raw)
	fixture.nonce = u.Query().Get("nonce")
	state := u.Query().Get("state")
	verifier := pendingVerifier(t, ring, fake)

	view, err := svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-1", State: state, ClientID: issued,
	})
	require.NoError(t, err)
	assert.Equal(t, "chatgpt_plan", view.Kind)
	assert.Equal(t, "openai_responses", view.Adapter)
	assert.Equal(t, "active", view.Status)
	assert.Equal(t, "", view.CredentialLast4)

	form := fixture.lastForm()
	require.NotNil(t, form)
	assert.Equal(t, "authorization_code", form.Get("grant_type"))
	assert.Equal(t, "gpt-code-1", form.Get("code"))
	assert.Equal(t, verifier, form.Get("code_verifier"))
	assert.Equal(t, issued, form.Get("client_id"))
	assert.Equal(t, "http://127.0.0.1:1455/auth/callback", form.Get("redirect_uri"))
	assert.Equal(t, "https://api.openai.com/v1", form.Get("resource"))

	fake.mu.Lock()
	require.Len(t, fake.rows, 1)
	var row db.ProviderConnection
	for _, r := range fake.rows {
		row = r
	}
	fake.mu.Unlock()
	plain, err := ring.DecryptString(row.KeyID, row.CredentialEnc, row.Nonce)
	require.NoError(t, err)
	var bundle chatgptCredential
	require.NoError(t, json.Unmarshal([]byte(plain), &bundle))
	assert.Equal(t, "access-token-1", bundle.AccessToken)
	assert.Equal(t, "refresh-token-1", bundle.RefreshToken)
	assert.Equal(t, issued, bundle.ClientID)
	assert.True(t, bundle.ExpiresAt.After(time.Now().Add(59*time.Minute)))
	meta := parseChatGPTMeta(row.Meta)
	assert.Equal(t, issued, meta.ClientID)
	assert.Equal(t, "urn:uuid:123e4567-e89b-12d3-a456-426614174000", meta.HostID)
	assert.Equal(t, "user-sub-1", meta.Subject)
	assert.Equal(t, "gpt@example.com", meta.Email)
	assert.NotContains(t, string(row.Meta), "access-token-1")
	assert.NotContains(t, string(row.Meta), "refresh-token-1")
	for _, payload := range fake.eventPayloads("connection_added") {
		assert.NotContains(t, payload, "access-token-1")
		assert.NotContains(t, payload, "refresh-token-1")
	}

	// Replay is rejected without a second exchange.
	_, err = svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-1", State: state, ClientID: issued,
	})
	assert.True(t, errors.Is(err, ErrOAuthStateInvalid))
	assert.Equal(t, int32(1), fixture.tokenHits.Load())
}

func TestChatGPTCompleteMissingIssuedClientRejected(t *testing.T) {
	f := newChatGPTFixture(t, func(url.Values) (int, map[string]any) { return 500, nil })
	svc, _, _ := newOAuthTestService(t, f.options(true))
	ctx := context.Background()
	user := testUUID(8)
	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), pgtype.UUID{})
	require.NoError(t, err)
	state := parseOAuthURL(t, raw).Query().Get("state")
	_, err = svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-1", State: state, ClientID: "",
	})
	assert.True(t, errors.Is(err, ErrOAuthCallbackInvalid))
	assert.Equal(t, int32(0), f.tokenHits.Load(), "incomplete registration must not reach the token endpoint")
}

func TestChatGPTCompleteScopeNotGrantedRejected(t *testing.T) {
	const issued = "oaiapp_test123"
	var fixture *chatGPTFixture
	fixture = newChatGPTFixture(t, func(url.Values) (int, map[string]any) {
		return 200, map[string]any{
			"access_token":  "access-token-1",
			"refresh_token": "refresh-token-1",
			"id_token":      makeIDToken(fixture.key, fixture.kid, chatGPTClaims(fixture.nonce, issued)),
			"token_type":    "Bearer", "expires_in": 3600,
			"scope": "openid profile email offline_access",
		}
	})
	svc, fake, _ := newOAuthTestService(t, fixture.options(true))
	ctx := context.Background()
	user := testUUID(9)
	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), pgtype.UUID{})
	require.NoError(t, err)
	u := parseOAuthURL(t, raw)
	fixture.nonce = u.Query().Get("nonce")
	_, err = svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-1", State: u.Query().Get("state"), ClientID: issued,
	})
	assert.True(t, errors.Is(err, ErrOAuthCallbackInvalid))
	fake.mu.Lock()
	assert.Empty(t, fake.rows, "plan usage not granted: nothing may be stored")
	fake.mu.Unlock()
}

func TestChatGPTCompleteBadIDTokenSignatureRejected(t *testing.T) {
	const issued = "oaiapp_test123"
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	var fixture *chatGPTFixture
	fixture = newChatGPTFixture(t, func(url.Values) (int, map[string]any) {
		return 200, map[string]any{
			"access_token":  "access-token-1",
			"refresh_token": "refresh-token-1",
			// Signed by a different key than the JWKS advertises.
			"id_token":   makeIDToken(otherKey, "test-key-1", chatGPTClaims(fixture.nonce, issued)),
			"token_type": "Bearer", "expires_in": 3600,
			"scope": ChatGPTScopes,
		}
	})
	svc, fake, _ := newOAuthTestService(t, fixture.options(true))
	ctx := context.Background()
	user := testUUID(10)
	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), pgtype.UUID{})
	require.NoError(t, err)
	u := parseOAuthURL(t, raw)
	fixture.nonce = u.Query().Get("nonce")
	_, err = svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-1", State: u.Query().Get("state"), ClientID: issued,
	})
	assert.True(t, errors.Is(err, ErrOAuthCallbackInvalid))
	fake.mu.Lock()
	assert.Empty(t, fake.rows)
	fake.mu.Unlock()
}

func insertChatGPTRow(t *testing.T, fake *fakeConnectionQuerier, ring *Keyring, user pgtype.UUID, bundle chatgptCredential, meta chatgptMeta) db.ProviderConnection {
	t.Helper()
	raw, err := json.Marshal(bundle)
	require.NoError(t, err)
	enc, nonce, keyID, err := ring.Encrypt(raw)
	require.NoError(t, err)
	metaRaw, err := json.Marshal(meta)
	require.NoError(t, err)
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	row := db.ProviderConnection{
		ID: testUUID(60), UserID: user,
		Kind: "chatgpt_plan", Adapter: "openai_responses",
		BaseUrl:       pgtype.Text{String: OpenAIBaseURL, Valid: true},
		CredentialEnc: enc, Nonce: nonce, KeyID: keyID,
		Label: "ChatGPT", Meta: metaRaw, Status: "active",
		CreatedAt: now, UpdatedAt: now,
	}
	fake.mu.Lock()
	fake.rows[row.ID.String()] = row
	fake.mu.Unlock()
	return row
}

func expiredChatGPTBundle() chatgptCredential {
	return chatgptCredential{
		AccessToken:  "access-token-old",
		RefreshToken: "refresh-token-old-secret",
		IDToken:      "retained-id-token",
		TokenType:    "Bearer",
		ExpiresAt:    time.Now().Add(-time.Hour),
		Scopes:       []string{"openid", "profile", "email", "offline_access", "resource.invoke", "chatgpt.tokens.use.direct"},
		ClientID:     "oaiapp_test123",
	}
}

func expiredChatGPTMeta(bundle chatgptCredential) chatgptMeta {
	return chatgptMeta{
		ClientID:  bundle.ClientID,
		HostID:    "urn:uuid:123e4567-e89b-12d3-a456-426614174000",
		Scopes:    bundle.Scopes,
		ExpiresAt: bundle.ExpiresAt,
		Issuer:    DefaultChatGPTIssuer,
		Subject:   "user-sub-1",
		Email:     "gpt@example.com",
	}
}

func TestChatGPTReauthorizeUsesIssuedClientID(t *testing.T) {
	const issued = "oaiapp_test123"
	var fixture *chatGPTFixture
	fixture = newChatGPTFixture(t, func(form url.Values) (int, map[string]any) {
		return 200, map[string]any{
			"access_token":  "access-token-2",
			"refresh_token": "refresh-token-2",
			"id_token":      makeIDToken(fixture.key, fixture.kid, chatGPTClaims(fixture.nonce, issued)),
			"token_type":    "Bearer", "expires_in": 3600, "scope": ChatGPTScopes,
		}
	})
	svc, fake, ring := newOAuthTestService(t, fixture.options(true))
	ctx := context.Background()
	user := testUUID(11)
	existing := insertChatGPTRow(t, fake, ring, user, expiredChatGPTBundle(), expiredChatGPTMeta(expiredChatGPTBundle()))

	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), existing.ID)
	require.NoError(t, err)
	u := parseOAuthURL(t, raw)
	q := u.Query()
	assert.Equal(t, issued, q.Get("client_id"))
	assert.False(t, q.Has("agent_name_hint"), "agent hint is first-registration only")
	assert.Equal(t, "retained-id-token", q.Get("id_token_hint"))
	assert.Equal(t, "gpt@example.com", q.Get("login_hint"))
	fixture.nonce = q.Get("nonce")

	// Reauthorization callback may omit client_id.
	view, err := svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-2", State: q.Get("state"),
	})
	require.NoError(t, err)
	assert.Equal(t, existing.ID.String(), view.ID.String())
	assert.Equal(t, issued, fixture.lastForm().Get("client_id"))

	fake.mu.Lock()
	chatGPTRows := 0
	for _, r := range fake.rows {
		if r.Kind == "chatgpt_plan" {
			chatGPTRows++
		}
	}
	row := fake.rows[existing.ID.String()]
	fake.mu.Unlock()
	assert.Equal(t, 1, chatGPTRows, "reauthorization updates the same registration")
	plain, err := ring.DecryptString(row.KeyID, row.CredentialEnc, row.Nonce)
	require.NoError(t, err)
	var bundle chatgptCredential
	require.NoError(t, json.Unmarshal([]byte(plain), &bundle))
	assert.Equal(t, "refresh-token-2", bundle.RefreshToken)
	assert.Equal(t, "access-token-2", bundle.AccessToken)
}

func TestChatGPTReauthorizeRejectsForeignClientID(t *testing.T) {
	f := newChatGPTFixture(t, func(url.Values) (int, map[string]any) { return 500, nil })
	svc, fake, ring := newOAuthTestService(t, f.options(true))
	ctx := context.Background()
	user := testUUID(12)
	existing := insertChatGPTRow(t, fake, ring, user, expiredChatGPTBundle(), expiredChatGPTMeta(expiredChatGPTBundle()))
	raw, err := svc.StartChatGPTSignIn(ctx, user, oauthSessionID(), existing.ID)
	require.NoError(t, err)
	state := parseOAuthURL(t, raw).Query().Get("state")
	_, err = svc.CompleteChatGPTSignIn(ctx, user, oauthSessionID(), ChatGPTCallbackInput{
		Code: "gpt-code-2", State: state, ClientID: "oaiapp_someone_else",
	})
	assert.True(t, errors.Is(err, ErrOAuthCallbackInvalid))
	assert.Equal(t, int32(0), f.tokenHits.Load())
}

func TestChatGPTResolveRefreshRotatesToken(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = r.ParseForm()
		assert.Equal(t, "refresh_token", r.Form.Get("grant_type"))
		assert.Equal(t, "oaiapp_test123", r.Form.Get("client_id"))
		assert.Equal(t, "refresh-token-old-secret", r.Form.Get("refresh_token"))
		assert.Equal(t, "https://api.openai.com/v1", r.Form.Get("resource"))
		assert.Equal(t, "", r.Form.Get("scope"), "refresh omits scope to retain the grant")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-token-new","refresh_token":"refresh-token-new-secret","id_token":"id-token-new","token_type":"Bearer","expires_in":3600,"scope":"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"}`))
	}))
	defer upstream.Close()

	factory := &capturedFactory{}
	opts := ConnectionOptions{ProviderFactory: factory.build}
	svc, fake, ring := newOAuthTestService(t, opts)
	svc.chatgptEnabled = true
	svc.chatgptTokenURL = upstream.URL + "/oauth/token"
	svc.oauthHTTPClient = upstream.Client()
	ctx := context.Background()
	user := testUUID(13)
	row := insertChatGPTRow(t, fake, ring, user, expiredChatGPTBundle(), expiredChatGPTMeta(expiredChatGPTBundle()))

	provider, view, err := svc.Resolve(ctx, user, row.ID)
	require.NoError(t, err)
	assert.NotNil(t, provider)
	assert.Equal(t, "", view.CredentialLast4)
	assert.Equal(t, "access-token-new", factory.cfg.APIKey)
	assert.Equal(t, int32(1), hits.Load())

	stored, err := svc.decryptChatGPTBundle(fake.rows[row.ID.String()])
	require.NoError(t, err)
	assert.Equal(t, "access-token-new", stored.AccessToken)
	assert.Equal(t, "refresh-token-new-secret", stored.RefreshToken, "rotated refresh token must be persisted")
	assert.True(t, stored.ExpiresAt.After(time.Now().Add(59*time.Minute)))
	meta := parseChatGPTMeta(fake.rows[row.ID.String()].Meta)
	assert.True(t, meta.ExpiresAt.After(time.Now().Add(59*time.Minute)))

	// Second resolve uses the fresh token without another refresh.
	_, _, err = svc.Resolve(ctx, user, row.ID)
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())
	assert.Equal(t, "access-token-new", factory.cfg.APIKey)

	// List masking stays empty for ChatGPT bundles.
	views, err := svc.List(ctx, user)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, "", views[0].CredentialLast4)
}

func TestChatGPTResolveRefreshLockContention(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// Hold the refresh open so concurrent resolves pile up on the lock.
		time.Sleep(75 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-token-new","refresh_token":"refresh-token-new-secret","token_type":"Bearer","expires_in":3600,"scope":"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"}`))
	}))
	defer upstream.Close()

	svc, fake, ring := newOAuthTestService(t, ConnectionOptions{})
	var factoryCalls atomic.Int32
	svc.factory = func(cfg Config) (Provider, error) {
		factoryCalls.Add(1)
		assert.Equal(t, "access-token-new", cfg.APIKey)
		return &MockProvider{ModelID: "mock-1"}, nil
	}
	svc.chatgptTokenURL = upstream.URL + "/oauth/token"
	svc.oauthHTTPClient = upstream.Client()
	ctx := context.Background()
	user := testUUID(14)
	row := insertChatGPTRow(t, fake, ring, user, expiredChatGPTBundle(), expiredChatGPTMeta(expiredChatGPTBundle()))

	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, errs[i] = svc.Resolve(ctx, user, row.ID)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.Equal(t, int32(1), hits.Load(), "concurrent resolves must spend the rotating refresh token exactly once")
	assert.Equal(t, int32(workers), factoryCalls.Load())
}

func TestChatGPTResolveRefreshFailureMarksNeedsReconnect(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		// Echoes the refresh token; must be scrubbed from errors.
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh token refresh-token-old-secret was revoked"}`))
	}))
	defer upstream.Close()

	svc, fake, ring := newOAuthTestService(t, ConnectionOptions{})
	svc.chatgptTokenURL = upstream.URL + "/oauth/token"
	svc.oauthHTTPClient = upstream.Client()
	ctx := context.Background()
	user := testUUID(15)
	row := insertChatGPTRow(t, fake, ring, user, expiredChatGPTBundle(), expiredChatGPTMeta(expiredChatGPTBundle()))

	_, _, err := svc.Resolve(ctx, user, row.ID)
	require.Error(t, err)
	assert.Equal(t, ErrAuthFailed, CodeOf(err))
	assert.NotContains(t, err.Error(), "refresh-token-old-secret")
	assert.NotContains(t, err.Error(), "access-token-old")

	fake.mu.Lock()
	stored := fake.rows[row.ID.String()]
	fake.mu.Unlock()
	assert.Equal(t, "needs_reconnect", stored.Status)
}

func TestChatGPTHostIDValidation(t *testing.T) {
	svc, _, _ := newOAuthTestService(t, ConnectionOptions{ChatGPTEnabled: true})
	svc.chatgptHostID = ""
	_, err := svc.StartChatGPTSignIn(context.Background(), testUUID(16), oauthSessionID(), pgtype.UUID{})
	assert.True(t, errors.Is(err, ErrConnectionNotConfigured))
	svc.chatgptHostID = "some-user@example.com"
	_, err = svc.StartChatGPTSignIn(context.Background(), testUUID(16), oauthSessionID(), pgtype.UUID{})
	assert.True(t, errors.Is(err, ErrConnectionNotConfigured), "email-shaped host ids must be rejected")
	assert.Contains(t, strings.ToLower(err.Error()), "host")
}
