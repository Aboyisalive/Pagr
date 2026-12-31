// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
)

// workerBacklogDegradedAfterSeconds is how long the oldest waiting
// River job may sit before /readyz reports the worker check as
// degraded. The threshold only affects the reported check, never
// readiness: a busy queue must not pull the only instance out.
const workerBacklogDegradedAfterSeconds = 5 * 60

// healthResponse is the body returned by GET /healthz and GET /readyz.
// Checks (readyz only) names each dependency checked: "ok", "failed",
// "degraded", or "not_configured". Details never leak underlying errors.
type healthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
	// WorkerBacklogOldestSeconds is the age (integer seconds) of the
	// oldest waiting River job, when there is one. Omitted when there
	// is no backlog or no backlog probe is configured; a pointer so an
	// age of zero still serialises.
	WorkerBacklogOldestSeconds *int64 `json:"worker_backlog_oldest_seconds,omitempty"`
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

// Pinger is a dependency readyz can probe (sidecar, converter, blob store).
type Pinger interface {
	Ping(ctx context.Context) error
}

// handleReadyz handles GET /readyz (Phase 12): 200 only when every
// configured dependency answers within readyTimeout — Postgres, the
// extraction sidecar, and the blob store. An unconfigured database is
// not-ready (existing behaviour); unconfigured sidecar/blob/converter
// are reported as not_configured without failing readiness, so a
// database-only deployment still probes green. A configured converter
// that fails its ping is not-ready, consistent with the sidecar:
// document ingestion depends on it in the production stack.
//
// The worker check is the exception: it never affects readiness. A
// long or unqueryable River backlog reports "degraded" (with
// worker_backlog_oldest_seconds when known) but the instance stays
// ready — pulling the only instance out because its queue is busy
// would make the backlog worse, not better.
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
	probe("converter", s.converter, false)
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

	var backlogSeconds *int64
	if s.workerBacklog == nil {
		checks["worker"] = "not_configured"
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		oldestSeconds, hasBacklog, err := s.workerBacklog(ctx)
		cancel()
		switch {
		case err != nil:
			// e.g. river_job does not exist yet (pre-migration) or the
			// database is unreachable. Degraded, never not-ready, and
			// no age to report.
			s.logger.WarnContext(r.Context(), "readyz: worker backlog query failed",
				"dependency", "worker", "error", err)
			checks["worker"] = "degraded"
		case !hasBacklog:
			checks["worker"] = "ok"
		default:
			seconds := int64(oldestSeconds)
			if seconds < 0 {
				seconds = 0
			}
			backlogSeconds = &seconds
			if oldestSeconds > workerBacklogDegradedAfterSeconds {
				checks["worker"] = "degraded"
			} else {
				checks["worker"] = "ok"
			}
		}
	}

	resp := healthResponse{Status: "ok", Checks: checks, WorkerBacklogOldestSeconds: backlogSeconds}
	status := http.StatusOK
	if !ready {
		resp.Status = "not_ready"
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}
