// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"net/http"
)

// ProblemDetails is an RFC 7807 problem-details response body. (Named
// distinctly from the generated OpenAPI Problem schema type.)
type ProblemDetails struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

// WriteProblem writes p as application/problem+json. Missing fields are
// filled with sensible defaults: Type "about:blank", Title from the HTTP
// status text, and Instance from the request path.
func WriteProblem(w http.ResponseWriter, r *http.Request, p ProblemDetails) {
	if p.Status == 0 {
		p.Status = http.StatusInternalServerError
	}
	if p.Type == "" {
		p.Type = "about:blank"
	}
	if p.Title == "" {
		p.Title = http.StatusText(p.Status)
	}
	if p.Instance == "" && r != nil {
		p.Instance = r.URL.Path
	}

	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	// The response is already committed at this point; a failed encode can
	// only truncate an error body, which the logging middleware will note
	// via the status code.
	_ = json.NewEncoder(w).Encode(p)
}

// WriteNotImplemented writes a 501 problem. Phase 1 stub handlers use it;
// Phase 2 replaces them with real implementations.
func WriteNotImplemented(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, r, ProblemDetails{
		Status: http.StatusNotImplemented,
		Title:  "Not Implemented",
		Detail: detail,
	})
}

// WriteInternalError writes a generic 500 problem without leaking internals.
func WriteInternalError(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, ProblemDetails{
		Status: http.StatusInternalServerError,
		Title:  "Internal Server Error",
		Detail: "internal error",
	})
}

// WriteBadRequest writes a 400 problem with the given detail.
func WriteBadRequest(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, r, ProblemDetails{Status: http.StatusBadRequest, Detail: detail})
}

// WriteUnauthorized writes a 401 problem.
func WriteUnauthorized(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, r, ProblemDetails{Status: http.StatusUnauthorized, Detail: detail})
}

// WriteForbidden writes a 403 problem.
func WriteForbidden(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, r, ProblemDetails{Status: http.StatusForbidden, Detail: detail})
}

// WriteNotFound writes a 404 problem.
func WriteNotFound(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, ProblemDetails{
		Status: http.StatusNotFound,
		Title:  "Not Found",
		Detail: "resource not found",
	})
}
