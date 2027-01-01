// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Handler tests for the Phase 3B OAuth flows with the provider layer
// stubbed behind the connectionService interface and the session stubbed
// via the userResolver seam, so they run without a database. The real
// service behaviour (PKCE, state consumption, token exchange, JWKS) is
// covered in internal/providers/oauth_test.go.

func oauthTestUUID(first, last byte) pgtype.UUID {
	var b [16]byte
	b[0] = first
	b[15] = last
	return pgtype.UUID{Bytes: b, Valid: true}
}

var (
	oauthUserID    = oauthTestUUID(0xa1, 0x01)
	oauthSessionID = oauthTestUUID(0xb2, 0x02)
)

type stubConnService struct {
	startORURL     string
	startORErr     error
	startORUser    pgtype.UUID
	startORSession pgtype.UUID

	completeORView  providers.ConnectionView
	completeORErr   error
	completeORCode  string
	completeORState string

	startGPTURL    string
	startGPTErr    error
	startGPTReauth pgtype.UUID
	startGPTCalled bool

	completeGPTView providers.ConnectionView
	completeGPTErr  error
	completeGPTIn   providers.ChatGPTCallbackInput

	transcribeResult providers.TranscribeResult
	transcribeErr    error
	transcribeIn     providers.TranscribeInput
	transcribeUser   pgtype.UUID
	transcribeConnID pgtype.UUID
}

func (s *stubConnService) List(context.Context, pgtype.UUID) ([]providers.ConnectionView, error) {
	return nil, errors.New("stub: List not expected")
}
func (s *stubConnService) ListPage(context.Context, pgtype.UUID, int32, int32) ([]providers.ConnectionView, error) {
	return nil, errors.New("stub: ListPage not expected")
}
func (s *stubConnService) Create(context.Context, pgtype.UUID, providers.CreateInput) (providers.ConnectionView, error) {
	return providers.ConnectionView{}, errors.New("stub: Create not expected")
}
func (s *stubConnService) Delete(context.Context, pgtype.UUID, pgtype.UUID) error {
	return errors.New("stub: Delete not expected")
}
func (s *stubConnService) UpdateDefaultModel(_ context.Context, _, _ pgtype.UUID, model string) (providers.ConnectionView, error) {
	return providers.ConnectionView{DefaultModel: model}, nil
}

func (s *stubConnService) TestConnection(context.Context, pgtype.UUID, pgtype.UUID) ([]providers.Model, error) {
	return nil, errors.New("stub: TestConnection not expected")
}
func (s *stubConnService) ListConnectionModels(context.Context, pgtype.UUID, pgtype.UUID) ([]providers.Model, error) {
	return nil, errors.New("stub: ListConnectionModels not expected")
}
func (s *stubConnService) UsageToday(context.Context, pgtype.UUID) (db.CountProviderCallsTodayRow, error) {
	return db.CountProviderCallsTodayRow{}, errors.New("stub: UsageToday not expected")
}
func (s *stubConnService) Resolve(context.Context, pgtype.UUID, pgtype.UUID) (providers.Provider, providers.ConnectionView, error) {
	return nil, providers.ConnectionView{}, errors.New("stub: Resolve not expected")
}
func (s *stubConnService) TranscribeAudio(_ context.Context, userID, connectionID pgtype.UUID, in providers.TranscribeInput) (providers.TranscribeResult, error) {
	s.transcribeUser, s.transcribeConnID, s.transcribeIn = userID, connectionID, in
	if s.transcribeErr != nil {
		return providers.TranscribeResult{}, s.transcribeErr
	}
	if s.transcribeResult.Text != "" || s.transcribeResult.ProviderLabel != "" || s.transcribeResult.Model != "" {
		return s.transcribeResult, nil
	}
	return providers.TranscribeResult{Text: "transcribed words", ProviderLabel: "Groq", Model: "whisper-large-v3"}, nil
}

func (s *stubConnService) StartOpenRouterOAuth(_ context.Context, userID, sessionID pgtype.UUID) (string, error) {
	s.startORUser, s.startORSession = userID, sessionID
	return s.startORURL, s.startORErr
}
func (s *stubConnService) CompleteOpenRouterOAuth(_ context.Context, _, _ pgtype.UUID, code, state string) (providers.ConnectionView, error) {
	s.completeORCode, s.completeORState = code, state
	return s.completeORView, s.completeORErr
}
func (s *stubConnService) StartChatGPTSignIn(_ context.Context, _, _, reauth pgtype.UUID) (string, error) {
	s.startGPTCalled = true
	s.startGPTReauth = reauth
	return s.startGPTURL, s.startGPTErr
}
func (s *stubConnService) CompleteChatGPTSignIn(_ context.Context, _, _ pgtype.UUID, in providers.ChatGPTCallbackInput) (providers.ConnectionView, error) {
	s.completeGPTIn = in
	return s.completeGPTView, s.completeGPTErr
}

func oauthView(kind, adapter, last4 string) providers.ConnectionView {
	return providers.ConnectionView{
		ID: oauthTestUUID(0xc3, 0x03), Kind: kind, Adapter: adapter,
		Label: "Test", Status: "active", CredentialLast4: last4,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
}

// oauthTestRouter builds a Server with the stubbed provider layer and a
// stubbed authenticated user/session. BaseURL is the app origin the
// browser-mode callback redirects target.
func oauthTestRouter(svc connectionService) http.Handler {
	srv := NewServer(Options{Logger: testLogger(), BaseURL: "http://localhost:5173"})
	srv.connSvc = svc
	srv.userResolver = func(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
		return db.User{ID: oauthUserID}, db.Session{ID: oauthSessionID}, true
	}
	return srv.Router()
}

func oauthDo(router http.Handler, path string, acceptJSON bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if acceptJSON {
		req.Header.Set("Accept", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestOAuthOpenRouterStartRedirectsToProvider(t *testing.T) {
	target := "https://openrouter.ai/auth?callback_url=http%3A%2F%2Flocalhost%3A8080%2Fapi%2Fv1%2Fconnections%2Fopenrouter%2Fcallback&code_challenge=abc&code_challenge_method=S256&state=xyz&key_label=PAGR"
	stub := &stubConnService{startORURL: target}
	router := oauthTestRouter(stub)

	// No X-Pagr-CSRF header: safe-method GET navigation is exempt; the
	// session+state binding is the protection.
	rec := oauthDo(router, "/api/v1/connections/openrouter/start", false)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	assert.Equal(t, target, rec.Header().Get("Location"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, oauthUserID, stub.startORUser)
	assert.Equal(t, oauthSessionID, stub.startORSession)
}

func TestOAuthOpenRouterStartNotConfigured503(t *testing.T) {
	stub := &stubConnService{startORErr: fmt.Errorf("%w: openrouter callback URL is not configured", providers.ErrConnectionNotConfigured)}
	router := oauthTestRouter(stub)
	rec := oauthDo(router, "/api/v1/connections/openrouter/start", false)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
}

func TestOAuthChatGPTStartRedirectAndReauthParam(t *testing.T) {
	const reauthID = "123e4567-e89b-12d3-a456-426614174000"
	stub := &stubConnService{startGPTURL: "https://auth.openai.com/api/accounts/authorize?client_id=dynamic_agent_client&state=xyz"}
	router := oauthTestRouter(stub)

	rec := oauthDo(router, "/api/v1/connections/chatgpt/start", false)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Header().Get("Location"), "auth.openai.com")
	assert.False(t, stub.startGPTReauth.Valid, "no connection_id means first registration")

	rec = oauthDo(router, "/api/v1/connections/chatgpt/start?connection_id="+reauthID, false)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	require.True(t, stub.startGPTReauth.Valid)
	assert.Equal(t, reauthID, stub.startGPTReauth.String())

	// Malformed uuid is rejected by the generated binder.
	rec = oauthDo(router, "/api/v1/connections/chatgpt/start?connection_id=not-a-uuid", false)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestOAuthChatGPTFlagOff403JSONAndRedirectBrowser(t *testing.T) {
	stub := &stubConnService{
		startGPTErr:    providers.ErrChatGPTDisabled,
		completeGPTErr: providers.ErrChatGPTDisabled,
	}
	router := oauthTestRouter(stub)

	rec := oauthDo(router, "/api/v1/connections/chatgpt/start", false)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	var problem ProblemDetails
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Contains(t, problem.Detail, "coming soon")

	rec = oauthDo(router, "/api/v1/connections/chatgpt/callback?code=c&state=s", true)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Contains(t, problem.Detail, "coming soon")

	rec = oauthDo(router, "/api/v1/connections/chatgpt/callback?code=c&state=s", false)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	assert.Equal(t,
		"http://localhost:5173/settings/connections/chatgpt?connection_error=disabled",
		rec.Header().Get("Location"))
}

func TestOAuthOpenRouterCallbackSuccessJSON(t *testing.T) {
	stub := &stubConnService{completeORView: oauthView("openrouter", "openai_chat", "1234")}
	router := oauthTestRouter(stub)

	rec := oauthDo(router, "/api/v1/connections/openrouter/callback?code=secret-code-xyz&state=state-xyz", true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"kind":"openrouter"`)
	assert.Contains(t, rec.Body.String(), `"credential_last4":"1234"`)
	assert.NotContains(t, rec.Body.String(), "secret-code-xyz")
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "secret-code-xyz", stub.completeORCode)
	assert.Equal(t, "state-xyz", stub.completeORState)
}

func TestOAuthOpenRouterCallbackSuccessBrowserRedirect(t *testing.T) {
	stub := &stubConnService{completeORView: oauthView("openrouter", "openai_chat", "1234")}
	router := oauthTestRouter(stub)

	rec := oauthDo(router, "/api/v1/connections/openrouter/callback?code=secret-code-xyz&state=state-xyz", false)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	loc := rec.Header().Get("Location")
	assert.Equal(t, "http://localhost:5173/settings/connections/openrouter?connected=openrouter", loc)
	assert.NotContains(t, loc, "secret-code-xyz")
	assert.NotContains(t, loc, "state-xyz")
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
}

func TestOAuthOpenRouterCallbackStateMismatch(t *testing.T) {
	stub := &stubConnService{completeORErr: fmt.Errorf("%w: probe", providers.ErrOAuthStateInvalid)}
	router := oauthTestRouter(stub)

	rec := oauthDo(router, "/api/v1/connections/openrouter/callback?code=code-1&state=wrong-state", true)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	var problem ProblemDetails
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Contains(t, problem.Detail, "state")
	assert.NotContains(t, rec.Body.String(), "wrong-state")

	rec = oauthDo(router, "/api/v1/connections/openrouter/callback?code=code-1&state=wrong-state", false)
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t,
		"http://localhost:5173/settings/connections/openrouter?connection_error=state_invalid",
		rec.Header().Get("Location"))
}

func TestOAuthChatGPTCallbackPassthroughAndSuccess(t *testing.T) {
	stub := &stubConnService{completeGPTView: oauthView("chatgpt_plan", "openai_responses", "")}
	router := oauthTestRouter(stub)
	path := "/api/v1/connections/chatgpt/callback?code=gpt-code&state=gpt-state&client_id=oaiapp_test123&scope=openid+chatgpt.tokens.use.direct"

	rec := oauthDo(router, path, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"kind":"chatgpt_plan"`)
	assert.Equal(t, "gpt-code", stub.completeGPTIn.Code)
	assert.Equal(t, "gpt-state", stub.completeGPTIn.State)
	assert.Equal(t, "oaiapp_test123", stub.completeGPTIn.ClientID)
	assert.Contains(t, stub.completeGPTIn.Scope, "chatgpt.tokens.use.direct")

	rec = oauthDo(router, path, false)
	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	assert.Equal(t,
		"http://localhost:5173/settings/connections/chatgpt?connected=chatgpt",
		rec.Header().Get("Location"))

	// Provider error parameter reaches the service untouched.
	stub.completeGPTErr = fmt.Errorf("%w: provider returned an authorization error", providers.ErrOAuthCallbackInvalid)
	rec = oauthDo(router, "/api/v1/connections/chatgpt/callback?error=access_denied&state=gpt-state", true)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "access_denied", stub.completeGPTIn.Error)
	assert.NotContains(t, rec.Body.String(), "access_denied")
}

func TestOAuthCallbackUpstreamErrorMapsTo502JSON(t *testing.T) {
	stub := &stubConnService{
		completeORErr: &providers.ProviderError{Code: providers.ErrUpstreamError, Message: "upstream boom"},
	}
	router := oauthTestRouter(stub)
	rec := oauthDo(router, "/api/v1/connections/openrouter/callback?code=c&state=s", true)
	require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())

	// Browser mode collapses upstream failures to a fixed code.
	rec = oauthDo(router, "/api/v1/connections/openrouter/callback?code=c&state=s", false)
	require.Equal(t, http.StatusFound, rec.Code)
	loc := rec.Header().Get("Location")
	if u, err := url.Parse(loc); err == nil {
		assert.Equal(t, "upstream", u.Query().Get("connection_error"))
	} else {
		t.Fatalf("bad redirect %q: %v", loc, err)
	}
}

func TestOAuthUnauthenticated401AndUnconfigured503(t *testing.T) {
	// No session: the resolver writes the same 401 requireUser would.
	srv := NewServer(Options{Logger: testLogger()})
	srv.connSvc = &stubConnService{}
	srv.userResolver = func(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
		WriteUnauthorized(w, r, "a valid session is required")
		return db.User{}, db.Session{}, false
	}
	rec := oauthDo(srv.Router(), "/api/v1/connections/openrouter/start", false)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Authenticated but no connection service configured (no pool/key).
	srv2 := NewServer(Options{Logger: testLogger()})
	srv2.userResolver = func(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
		return db.User{ID: oauthUserID}, db.Session{ID: oauthSessionID}, true
	}
	rec = oauthDo(srv2.Router(), "/api/v1/connections/chatgpt/start", false)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
}
