// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Provider connection handlers (Phase 3A). Connections are per-user, not
// per-notebook, so authorization is the session plus the service-level
// ownership check (foreign ids are 404, never 403); notebook actions
// still go through access.Can. CSRF is enforced by middleware plus the
// generated header parameters. Credentials are write-only here: the
// plaintext key in CreateConnectionRequest is encrypted by the service
// and never appears in responses or logs.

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
func (s *Server) ListConnections(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	views, err := s.connSvc.List(r.Context(), user.ID)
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
func (s *Server) ListConnectionModels(w http.ResponseWriter, r *http.Request, id ConnectionID) {
	user, ok := s.requireConnections(w, r)
	if !ok {
		return
	}
	models, err := s.connSvc.ListConnectionModels(r.Context(), user.ID, connectionUUID(id))
	if err != nil {
		s.writeProviderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ProviderModelListResponse{Items: toAPIModels(models)})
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

// OAuth start/callback stubs (Phase 3B). Authenticated requests get a
// clear 501; the browser flows land with OpenRouter PKCE and Sign in
// with ChatGPT behind their feature flags.

func (s *Server) oauthStub(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.requireUser(w, r); !ok {
		return
	}
	WriteNotImplemented(w, r, "OAuth provider connection flows are not available yet (Phase 3B)")
}

// StartOpenRouterConnection implements GET /api/v1/connections/openrouter/start.
func (s *Server) StartOpenRouterConnection(w http.ResponseWriter, r *http.Request) {
	s.oauthStub(w, r)
}

// OpenRouterConnectionCallback implements GET /api/v1/connections/openrouter/callback.
func (s *Server) OpenRouterConnectionCallback(w http.ResponseWriter, r *http.Request) {
	s.oauthStub(w, r)
}

// StartChatGPTConnection implements GET /api/v1/connections/chatgpt/start.
func (s *Server) StartChatGPTConnection(w http.ResponseWriter, r *http.Request) {
	s.oauthStub(w, r)
}

// ChatGPTConnectionCallback implements GET /api/v1/connections/chatgpt/callback.
func (s *Server) ChatGPTConnectionCallback(w http.ResponseWriter, r *http.Request) {
	s.oauthStub(w, r)
}
