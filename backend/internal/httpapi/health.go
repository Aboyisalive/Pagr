// SPDX-License-Identifier: AGPL-3.0-only

// Package httpapi contains the HTTP handlers for the Pagr API.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// healthResponse is the body returned by GET /healthz.
type healthResponse struct {
	Status string `json:"status"`
}

// NewRouter returns the HTTP router. Phase 0 registers only /healthz.
func NewRouter() http.Handler {
	r := chi.NewRouter()
	r.Get("/healthz", Healthz)
	return r
}

// Healthz handles GET /healthz, returning 200 {"status":"ok"}.
func Healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(healthResponse{Status: "ok"}); err != nil {
		slog.ErrorContext(r.Context(), "healthz: encode response", "error", err)
	}
}
