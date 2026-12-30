// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
)

// healthResponse is the body returned by GET /healthz and GET /readyz.
// Checks (readyz only) names each dependency checked: "ok", "failed",
// or "not_configured". Details never leak underlying errors.
type healthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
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

// Pinger is a dependency readyz can probe (sidecar, blob store).
type Pinger interface {
	Ping(ctx context.Context) error
}

// handleReadyz handles GET /readyz (Phase 12): 200 only when every
// configured dependency answers within readyTimeout — Postgres, the
// extraction sidecar, and the blob store. An unconfigured database is
// not-ready (existing behaviour); unconfigured sidecar/blob are
// reported as not_configured without failing readiness, so a
// database-only deployment still probes green.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	checks := map[string]string{}
	ready := true
	probe := func(name string, p Pinger, required bool) {
		if p == nil {
			checks[name] = "not_configured"
			if required {
				ready = false
			}
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if err := p.Ping(ctx); err != nil {
			s.logger.WarnContext(r.Context(), "readyz: dependency ping failed",
				"dependency", name, "error", err)
			checks[name] = "failed"
			ready = false
			return
		}
		checks[name] = "ok"
	}
	probe("database", s.db, true)
	probe("sidecar", s.sidecar, false)
	var blobs Pinger
	if s.blobs != nil {
		if p, ok := s.blobs.(Pinger); ok {
			blobs = p
		} else {
			checks["blobs"] = "not_configured"
		}
	}
	if _, done := checks["blobs"]; !done {
		probe("blobs", blobs, false)
	}
	if !ready {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(healthResponse{Status: "not_ready", Checks: checks})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(healthResponse{Status: "ok", Checks: checks})
}
