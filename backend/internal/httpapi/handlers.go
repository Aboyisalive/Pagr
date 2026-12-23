// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import "net/http"

// Server implements the generated ServerInterface (api.gen.go). Auth and
// notebook handlers live in auth.go and notebooks.go.

var _ ServerInterface = (*Server)(nil)

// GetHealthz implements GET /healthz.
func (s *Server) GetHealthz(w http.ResponseWriter, r *http.Request) {
	s.handleHealthz(w, r)
}

// GetReadyz implements GET /readyz.
func (s *Server) GetReadyz(w http.ResponseWriter, r *http.Request) {
	s.handleReadyz(w, r)
}
