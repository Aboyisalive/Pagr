// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
)

// Server implements the generated ServerInterface (api.gen.go). Health and
// readiness are real; every auth/notebook operation is a Phase 1 stub that
// returns 501 problem details until Phase 2 implements it.

var _ ServerInterface = (*Server)(nil)

// GetHealthz implements GET /healthz.
func (s *Server) GetHealthz(w http.ResponseWriter, r *http.Request) {
	s.handleHealthz(w, r)
}

// GetReadyz implements GET /readyz.
func (s *Server) GetReadyz(w http.ResponseWriter, r *http.Request) {
	s.handleReadyz(w, r)
}

// Signup is a Phase 1 stub; Phase 2 implements accounts.
func (s *Server) Signup(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "signup is not implemented yet")
}

// Login is a Phase 1 stub; Phase 2 implements accounts.
func (s *Server) Login(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "login is not implemented yet")
}

// Logout is a Phase 1 stub; Phase 2 implements accounts.
func (s *Server) Logout(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "logout is not implemented yet")
}

// GetMe is a Phase 1 stub; Phase 2 implements accounts.
func (s *Server) GetMe(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "get me is not implemented yet")
}

// UpdateMe is a Phase 1 stub; Phase 2 implements accounts.
func (s *Server) UpdateMe(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "update me is not implemented yet")
}

// ListNotebooks is a Phase 1 stub; Phase 2 implements notebooks.
func (s *Server) ListNotebooks(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "list notebooks is not implemented yet")
}

// CreateNotebook is a Phase 1 stub; Phase 2 implements notebooks.
func (s *Server) CreateNotebook(w http.ResponseWriter, r *http.Request) {
	WriteNotImplemented(w, r, "create notebook is not implemented yet")
}

// GetNotebook is a Phase 1 stub; Phase 2 implements notebooks.
func (s *Server) GetNotebook(w http.ResponseWriter, r *http.Request, _ NotebookID) {
	WriteNotImplemented(w, r, "get notebook is not implemented yet")
}

// UpdateNotebook is a Phase 1 stub; Phase 2 implements notebooks.
func (s *Server) UpdateNotebook(w http.ResponseWriter, r *http.Request, _ NotebookID) {
	WriteNotImplemented(w, r, "update notebook is not implemented yet")
}

// DeleteNotebook is a Phase 1 stub; Phase 2 implements notebooks.
func (s *Server) DeleteNotebook(w http.ResponseWriter, r *http.Request, _ NotebookID) {
	WriteNotImplemented(w, r, "delete notebook is not implemented yet")
}
