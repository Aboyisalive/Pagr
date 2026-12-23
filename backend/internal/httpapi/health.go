// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
)

// healthResponse is the body returned by GET /healthz and GET /readyz.
type healthResponse struct {
	Status string `json:"status"`
}

// Healthz handles GET /healthz, returning 200 {"status":"ok"}. Kept as a
// package-level handler for callers that only need the liveness probe.
func Healthz(w http.ResponseWriter, r *http.Request) {
	writeHealth(w, r)
}

func writeHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(healthResponse{Status: "ok"})
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeHealth(w, r)
}

// handleReadyz handles GET /readyz: 200 only when the database answers a
// ping within readyTimeout, otherwise a 503 problem (details never leak
// the underlying error).
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "database is not configured",
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		s.logger.WarnContext(r.Context(), "readyz: database ping failed", "error", err)
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "database is not ready",
		})
		return
	}
	writeHealth(w, r)
}
