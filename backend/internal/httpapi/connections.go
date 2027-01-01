// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Provider connection handlers (Phase 3A) and OAuth connection flows
// (Phase 3B, below). Connections are per-user, not per-notebook, so
// authorization is the session plus the service-level ownership check
// (foreign ids are 404, never 403); notebook actions still go through
// access.Can. CSRF is enforced by middleware plus the generated header
// parameters on mutating requests. Credentials are write-only here: the
// plaintext key in CreateConnectionRequest is encrypted by the service
// and never appears in responses or logs.

// connectionService is the provider-layer surface these handlers need.
// *providers.ConnectionService satisfies it; handler tests stub it.
type connectionService interface {
	List(ctx context.Context, userID pgtype.UUID) ([]providers.ConnectionView, error)
	ListPage(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]providers.ConnectionView, error)
	Create(ctx context.Context, userID pgtype.UUID, in providers.CreateInput) (providers.ConnectionView, error)
	Delete(ctx context.Context, userID, id pgtype.UUID) error
	UpdateDefaultModel(ctx context.Context, userID, id pgtype.UUID, model string) (providers.ConnectionView, error)
	TestConnection(ctx context.Context, userID, id pgtype.UUID) ([]providers.Model, error)
	ListConnectionModels(ctx context.Context, userID, id pgtype.UUID) ([]providers.Model, error)
	UsageToday(ctx context.Context, userID pgtype.UUID) (db.CountProviderCallsTodayRow, error)
	// Resolve decrypts one of the user's connections into a ready
	// provider (Phase 5B cited chat runs on the caller's connection).
	Resolve(ctx context.Context, userID, id pgtype.UUID) (providers.Provider, providers.ConnectionView, error)
	// TranscribeAudio transcribes dictation audio with the user's own
	// connected provider (cloud dictation; audio never stored).
	TranscribeAudio(ctx context.Context, userID, connectionID pgtype.UUID, in providers.TranscribeInput) (providers.TranscribeResult, error)

	// Phase 3B OAuth flows (AI integration plan 5.2/5.3).
	StartOpenRouterOAuth(ctx context.Context, userID, sessionID pgtype.UUID) (string, error)
	CompleteOpenRouterOAuth(ctx context.Context, userID, sessionID pgtype.UUID, code, state string) (providers.ConnectionView, error)
	StartChatGPTSignIn(ctx context.Context, userID, sessionID, reauthConnectionID pgtype.UUID) (string, error)
	CompleteChatGPTSignIn(ctx context.Context, userID, sessionID pgtype.UUID, in providers.ChatGPTCallbackInput) (providers.ConnectionView, error)
}

var _ connectionService = (*providers.ConnectionService)(nil)

func toAPIConnection(view providers.ConnectionView) ProviderConnection {
	out := ProviderConnection{
		Id:        openapi_types.UUID(view.ID.Bytes),
		Kind:      ProviderConnectionKind(view.Kind),
		Adapter:   ProviderConnectionAdapter(view.Adapter),
		Label:     view.Label,
		Status:    ProviderConnectionStatus(view.Status),
		CreatedAt: view.CreatedAt,
		UpdatedAt: view.UpdatedAt,
	}
	if view.BaseURL != "" {
		base := view.BaseURL
		out.BaseUrl = &base
	}
	if view.DefaultModel != "" {
		model := view.DefaultModel
		out.DefaultModel = &model
	}
	if view.CredentialLast4 != "" {
		last4 := view.CredentialLast4
		out.CredentialLast4 = &last4
	}
	out.LastUsedAt = view.LastUsedAt
	return out
}

func toAPIModels(models []providers.Model) []ProviderModel {
	out := make([]ProviderModel, 0, len(models))
	for _, m := range models {
		name := m.Name
		if name == "" {
			name = m.ID
		}
		out = append(out, ProviderModel{
			Id:            m.ID,
			Name:          name,
			Free:          m.Free,
			ContextLength: int32(m.ContextLength),
		})
	}
	return out
}

// requireConnections resolves the user and the connection service.
// Without a database requireUser already wrote the 503; without a
// master key the connection endpoints 503 the same way.
func (s *Server) requireConnections(w http.ResponseWriter, r *http.Request) (db.User, bool) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return db.User{}, false
	}
	if s.connSvc == nil {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "provider connections are not configured",
		})
		return db.User{}, false
	}
	return user, true
}

// writeProviderError maps service/provider errors to problem responses.
// Foreign or missing connections are 404 (no existence leak); provider
// failures carry their typed code in the problem type and detail.
func (s *Server) writeProviderError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, providers.ErrConnectionNotFound) {
		WriteNotFound(w, r)
		return
	}
	if errors.Is(err, providers.ErrConnectionNotConfigured) {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "provider connections are not configured",
		})
		return
	}
	if errors.Is(err, providers.ErrInvalidConnectionInput) {
		WriteBadRequest(w, r, "invalid connection request")
		return
	}
	var pe *providers.ProviderError
	if errors.As(err, &pe) {
		problemType := fmt.Sprintf("urn:pagr:provider-error:%s", pe.Code)
		detail := friendlyProviderDetail(pe)
		switch pe.Code {
		case providers.ErrAuthFailed:
			WriteProblem(w, r, ProblemDetails{Type: problemType, Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: detail})
		case providers.ErrNoCredits:
			WriteProblem(w, r, ProblemDetails{Type: problemType, Status: http.StatusPaymentRequired, Title: "Payment Required", Detail: detail})
		case providers.ErrRegionBlocked:
			WriteProblem(w, r, ProblemDetails{Type: problemType, Status: http.StatusForbidden, Title: "Forbidden", Detail: detail})
		case providers.ErrRateLimited:
			secs := int(pe.RetryAfter.Seconds())
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			WriteProblem(w, r, ProblemDetails{Type: problemType, Status: http.StatusTooManyRequests, Title: "Too Many Requests", Detail: detail})
		case providers.ErrUnsupportedRequest:
			WriteProblem(w, r, ProblemDetails{Type: problemType, Status: http.StatusBadRequest, Title: "Bad Request", Detail: detail})
		default:
			WriteProblem(w, r, ProblemDetails{Type: problemType, Status: http.StatusBadGateway, Title: "Bad Gateway", Detail: detail})
		}
		return
	}
	s.internalError(w, r, "provider connection operation", err)
}

func friendlyProviderDetail(pe *providers.ProviderError) string {
	var action string
	switch pe.Code {
	case providers.ErrAuthFailed:
		action = "the provider rejected this credential; reconnect or replace the key"
	case providers.ErrNoCredits:
		action = "this provider account has no credits; add credits or choose another model"
	case providers.ErrRegionBlocked:
		action = "the provider is not available for this account or region"
	case providers.ErrRateLimited:
		action = "rate limited by the provider; wait and retry"
	case providers.ErrModelUnavailable:
		action = "the requested model is not available on this connection"
	case providers.ErrUnsupportedRequest:
		action = "the provider rejected this request as unsupported"
	default:
		action = "the provider failed upstream; try again later"
	}
	if pe.Message != "" {
		return fmt.Sprintf("%s (%s): %s", action, pe.Code, pe.Message)
	}
	return fmt.Sprintf("%s (%s)", action, pe.Code)
}

func connectionUUID(id ConnectionID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

// ListConnections implements GET /api/v1/connections.
func (s *Server) ListConnections(w http.ResponseWriter, r *http.Request, params ListConnectionsParams) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	// SQL-paged in the service: only this page is decrypted for
	// masked last-4 hints.
	limit, offset := listPage32(params.Limit, params.Offset)
	views, err := s.connSvc.ListPage(r.Context(), user.ID, limit, offset)
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	items := make([]ProviderConnection, 0, len(views))
	for _, view := range views {
		items = append(items, toAPIConnection(view))
	}
	writeJSON(w, http.StatusOK, ConnectionListResponse{Items: items})
}

// CreateConnection implements POST /api/v1/connections.
func (s *Server) CreateConnection(w http.ResponseWriter, r *http.Request, _ CreateConnectionParams) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	var req CreateConnectionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := providers.CreateInput{
		Kind:   string(req.Kind),
		APIKey: req.ApiKey,
	}
	if req.Provider != nil {
		in.Provider = string(*req.Provider)
	}
	if req.Adapter != nil {
		in.Adapter = string(*req.Adapter)
	}
	if req.BaseUrl != nil {
		in.BaseURL = *req.BaseUrl
	}
	if req.DefaultModel != nil {
		in.DefaultModel = *req.DefaultModel
	}
	if req.Label != nil {
		in.Label = *req.Label
	}
	view, err := s.connSvc.Create(r.Context(), user.ID, in)
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toAPIConnection(view))
}

// DeleteConnection implements DELETE /api/v1/connections/{id}.
func (s *Server) DeleteConnection(w http.ResponseWriter, r *http.Request, id ConnectionID, _ DeleteConnectionParams) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	if err := s.connSvc.Delete(r.Context(), user.ID, connectionUUID(id)); err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UpdateConnection implements PATCH /api/v1/connections/{id}
// (default_model only; empty string clears it).
func (s *Server) UpdateConnection(w http.ResponseWriter, r *http.Request, id ConnectionID, _ UpdateConnectionParams) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	var req UpdateConnectionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.DefaultModel == nil {
		WriteBadRequest(w, r, "default_model is required (empty string clears it)")
		return
	}
	view, err := s.connSvc.UpdateDefaultModel(r.Context(), user.ID, connectionUUID(id), *req.DefaultModel)
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toAPIConnection(view))
}

// TestConnection implements POST /api/v1/connections/{id}/test.
func (s *Server) TestConnection(w http.ResponseWriter, r *http.Request, id ConnectionID, _ TestConnectionParams) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	models, err := s.connSvc.TestConnection(r.Context(), user.ID, connectionUUID(id))
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ConnectionTestResponse{Ok: true, Models: toAPIModels(models)})
}

// ListConnectionModels implements GET /api/v1/connections/{id}/models.
// The upstream catalogue is fetched whole by the service layer, so
// the page is sliced here preserving upstream order (see paginate).
func (s *Server) ListConnectionModels(w http.ResponseWriter, r *http.Request, id ConnectionID, params ListConnectionModelsParams) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	models, err := s.connSvc.ListConnectionModels(r.Context(), user.ID, connectionUUID(id))
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ProviderModelListResponse{Items: paginate(toAPIModels(models), params.Limit, params.Offset)})
}

// GetUsageToday implements GET /api/v1/usage/today.
func (s *Server) GetUsageToday(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	usage, err := s.connSvc.UsageToday(r.Context(), user.ID)
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	now := time.Now().UTC()
	day := openapi_types.Date{Time: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)}
	writeJSON(w, http.StatusOK, UsageTodayResponse{
		Day:        day,
		Calls:      usage.Calls,
		OkCalls:    usage.OkCalls,
		ErrorCalls: usage.ErrorCalls,
		TokensIn:   usage.TokensIn,
		TokensOut:  usage.TokensOut,
	})
}

// OAuth start/callback handlers (Phase 3B; AI integration plan 5.2/5.3).
//
// These are browser flows, not fetch APIs: start is a top-level navigation
// that 302s to the provider (the frontend button is a plain link/location
// assignment), and the provider redirects the browser back to the
// configured callback. Two callback deployments are supported:
//
//   - callback_url/redirect_uri points at this backend endpoint: the
//     browser lands here top-level, so success/failure reply 302 to the
//     app connections settings page (?connected=<provider> or
//     ?connection_error=<code>; codes only, never provider detail).
//   - callback_url/redirect_uri points at a frontend route (the shipped
//     defaults): the frontend page forwards code+state here with
//     Accept: application/json and gets 200 (masked connection) or an
//     RFC 7807 problem. The code still transits the frontend URL, which
//     is inherent to that deployment; the verifier never leaves the server.
//
// GETs are exempt from the X-Pagr-CSRF middleware (safe methods, and a
// cross-site provider redirect cannot set the header); protection is the
// session cookie (SameSite=Lax sends it on the top-level redirect back)
// plus the provider layer's single-use state bound to the initiating
// user+session. Responses carry no-store + no-referrer so codes/states
// in the request URL are not cached or leaked via Referer.

func strParam(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// requireOAuthUser resolves the session (or the test seam) and the
// connection service, mirroring requireConnections but keeping the
// session id the OAuth state binding needs.
func (s *Server) requireOAuthUser(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
	var user db.User
	var session db.Session
	var ok bool
	if s.userResolver != nil {
		user, session, ok = s.userResolver(w, r)
	} else {
		user, session, ok = s.requireUser(w, r)
	}
	if !ok {
		return db.User{}, db.Session{}, false
	}
	if s.connSvc == nil {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "provider connections are not configured",
		})
		return db.User{}, db.Session{}, false
	}
	return user, session, true
}

// writeOAuthError maps OAuth service errors to problem responses (JSON
// mode and the start handlers). Details are fixed strings: upstream
// bodies and wrapped messages may mention codes/tokens and must not be
// echoed (the provider layer already scrubs; this is defence in depth).
func (s *Server) writeOAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, providers.ErrChatGPTDisabled):
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusForbidden,
			Title:  "Forbidden",
			Detail: "Sign in with ChatGPT is coming soon",
		})
	case errors.Is(err, providers.ErrOAuthStateInvalid):
		WriteBadRequest(w, r, "invalid or expired OAuth state; restart the connection flow")
	case errors.Is(err, providers.ErrOAuthCallbackInvalid):
		WriteBadRequest(w, r, "OAuth callback could not be verified; restart the connection flow")
	case errors.Is(err, providers.ErrConnectionNotFound):
		WriteNotFound(w, r)
	case errors.Is(err, providers.ErrConnectionNotConfigured):
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "provider connections are not configured",
		})
	case errors.Is(err, providers.ErrInvalidConnectionInput):
		WriteBadRequest(w, r, "invalid connection request")
	default:
		// ProviderError codes (429 with Retry-After, 502, ...) and the
		// generic 500 fallback live in writeProviderError.
		s.writeProviderError(w, r, err)
	}
}

// oauthErrorCode maps an OAuth failure to the fixed code used in the
// browser-mode redirect (never any provider-supplied text).
func oauthErrorCode(err error) string {
	switch {
	case errors.Is(err, providers.ErrChatGPTDisabled):
		return "disabled"
	case errors.Is(err, providers.ErrOAuthStateInvalid):
		return "state_invalid"
	case errors.Is(err, providers.ErrOAuthCallbackInvalid):
		return "callback_invalid"
	case errors.Is(err, providers.ErrConnectionNotConfigured):
		return "not_configured"
	case errors.Is(err, providers.ErrConnectionNotFound):
		return "not_found"
	case errors.Is(err, providers.ErrInvalidConnectionInput):
		return "invalid_input"
	default:
		var pe *providers.ProviderError
		if errors.As(err, &pe) {
			return "upstream"
		}
		return "internal"
	}
}

func oauthWantsJSON(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json")
}

func oauthResponseHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func redirectOAuth(w http.ResponseWriter, r *http.Request, target string) {
	oauthResponseHeaders(w)
	http.Redirect(w, r, target, http.StatusFound)
}

// oauthReturnURL builds the app settings URL for browser-mode callback
// redirects. Base resolution: BaseURL, then AllowedOrigin, then the dev
// CORS origin; with none configured the path is relative to this origin.
func (s *Server) oauthReturnURL(provider string, query url.Values) string {
	base := s.baseURL
	if base == "" {
		base = s.allowedOrigin
	}
	if base == "" {
		base = s.corsOrigin
	}
	base = strings.TrimSuffix(base, "/")
	path := "/settings/connections/openrouter"
	if provider == "chatgpt" {
		path = "/settings/connections/chatgpt"
	}
	target := base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return target
}

// completeOAuthCallback finishes a callback in JSON or browser mode.
func (s *Server) completeOAuthCallback(w http.ResponseWriter, r *http.Request, provider string, complete func() (providers.ConnectionView, error)) {
	view, err := complete()
	if err != nil {
		if oauthWantsJSON(r) {
			oauthResponseHeaders(w)
			s.writeOAuthError(w, r, err)
			return
		}
		q := url.Values{"connection_error": {oauthErrorCode(err)}}
		redirectOAuth(w, r, s.oauthReturnURL(provider, q))
		return
	}
	if oauthWantsJSON(r) {
		oauthResponseHeaders(w)
		writeJSON(w, http.StatusOK, toAPIConnection(view))
		return
	}
	q := url.Values{"connected": {provider}}
	redirectOAuth(w, r, s.oauthReturnURL(provider, q))
}

// StartOpenRouterConnection implements GET /api/v1/connections/openrouter/start.
func (s *Server) StartOpenRouterConnection(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.requireOAuthUser(w, r)
	if !ok {
		return
	}
	target, err := s.connSvc.StartOpenRouterOAuth(r.Context(), user.ID, session.ID)
	if err != nil {
		s.writeOAuthError(w, r, err)
		return
	}
	redirectOAuth(w, r, target)
}

// OpenRouterConnectionCallback implements GET /api/v1/connections/openrouter/callback.
func (s *Server) OpenRouterConnectionCallback(w http.ResponseWriter, r *http.Request, params OpenRouterConnectionCallbackParams) {
	user, session, ok := s.requireOAuthUser(w, r)
	if !ok {
		return
	}
	s.completeOAuthCallback(w, r, "openrouter", func() (providers.ConnectionView, error) {
		return s.connSvc.CompleteOpenRouterOAuth(r.Context(), user.ID, session.ID, strParam(params.Code), strParam(params.State))
	})
}

// StartChatGPTConnection implements GET /api/v1/connections/chatgpt/start.
func (s *Server) StartChatGPTConnection(w http.ResponseWriter, r *http.Request, params StartChatGPTConnectionParams) {
	user, session, ok := s.requireOAuthUser(w, r)
	if !ok {
		return
	}
	reauth := pgtype.UUID{}
	if params.ConnectionId != nil {
		reauth = pgtype.UUID{Bytes: [16]byte(*params.ConnectionId), Valid: true}
	}
	target, err := s.connSvc.StartChatGPTSignIn(r.Context(), user.ID, session.ID, reauth)
	if err != nil {
		s.writeOAuthError(w, r, err)
		return
	}
	redirectOAuth(w, r, target)
}

// ChatGPTConnectionCallback implements GET /api/v1/connections/chatgpt/callback.
func (s *Server) ChatGPTConnectionCallback(w http.ResponseWriter, r *http.Request, params ChatGPTConnectionCallbackParams) {
	user, session, ok := s.requireOAuthUser(w, r)
	if !ok {
		return
	}
	s.completeOAuthCallback(w, r, "chatgpt", func() (providers.ConnectionView, error) {
		return s.connSvc.CompleteChatGPTSignIn(r.Context(), user.ID, session.ID, providers.ChatGPTCallbackInput{
			Code:     strParam(params.Code),
			State:    strParam(params.State),
			ClientID: strParam(params.ClientId),
			Scope:    strParam(params.Scope),
			Error:    strParam(params.Error),
		})
	})
}
