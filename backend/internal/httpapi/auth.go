// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
)

// maxJSONBody bounds auth/notebook request bodies.
const maxJSONBody = 64 << 10

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeJSONLimit(w, r, dst, maxJSONBody)
}

// decodeJSONLimit is decodeJSON with a caller-chosen body cap (client
// outputs carry a generated body, so they get more room).
func decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		WriteBadRequest(w, r, "request body must be valid JSON")
		return false
	}
	if dec.More() {
		WriteBadRequest(w, r, "request body must contain a single JSON object")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// clientIP returns the client IP to key rate limits on.
//
// The peer is the IP in RemoteAddr. X-Forwarded-For is honoured only
// when the peer is in TrustedProxies (PAGR_TRUSTED_PROXIES): behind a
// reverse proxy (Caddy in production) every request otherwise shares
// the proxy's single IP and one bucket. With no proxies configured
// nobody is trusted and the peer IP is returned as-is.
//
// When the peer is trusted, XFF is scanned right-to-left skipping
// trusted hops: the first untrusted entry is the client (anything to
// its left may be spoofed). If every entry is trusted the leftmost
// wins. Any malformed entry encountered while scanning falls back to
// the peer — a malformed chain is never trusted. Returned IPs are
// normalized via netip so equivalent forms share a bucket.
func (s *Server) clientIP(r *http.Request) string {
	peer, ok := peerAddr(r.RemoteAddr)
	if !ok {
		return r.RemoteAddr
	}
	if !s.isTrustedProxy(peer) {
		return peer.String()
	}
	xff := r.Header.Get("X-Forwarded-For")
	if strings.TrimSpace(xff) == "" {
		return peer.String()
	}
	entries := strings.Split(xff, ",")
	var leftmost netip.Addr
	for i := len(entries) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(entries[i]))
		if err != nil || addr.Zone() != "" {
			return peer.String()
		}
		addr = addr.Unmap()
		leftmost = addr
		if !s.isTrustedProxy(addr) {
			return addr.String()
		}
	}
	// Every entry was trusted: use the leftmost.
	return leftmost.String()
}

// peerAddr extracts and normalizes the peer IP from RemoteAddr
// (host:port, handling IPv6 brackets). ok=false when RemoteAddr does
// not carry a parseable IP, in which case callers fall back to the
// raw RemoteAddr string.
func peerAddr(remoteAddr string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr // bare IP without a port
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func (s *Server) isTrustedProxy(addr netip.Addr) bool {
	if s == nil {
		return false
	}
	for _, prefix := range s.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Server) rateLimited(w http.ResponseWriter, r *http.Request, retry time.Duration) {
	secs := int(retry.Seconds())
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	WriteProblem(w, r, ProblemDetails{
		Status: http.StatusTooManyRequests,
		Title:  "Too Many Requests",
		Detail: "too many attempts; try again later",
	})
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return "", false
	}
	return email, true
}

func validPassword(pw string) bool { return len(pw) >= 8 && len(pw) <= 1024 }

func toAPIUser(u db.User) User {
	return User{
		Id:            openapi_types.UUID(u.ID.Bytes),
		Email:         openapi_types.Email(u.Email),
		DisplayName:   u.DisplayName,
		UiLanguage:    u.UiLanguage,
		AutoSummarize: u.AutoSummarize,
		CreatedAt:     u.CreatedAt.Time,
		UpdatedAt:     u.UpdatedAt.Time,
	}
}

// startSession creates a session row, sets the cookie, and (on login)
// rotates: any session presented with the request is deleted first.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, user db.User) bool {
	if cookie, err := r.Cookie(s.cookieName); err == nil && cookie.Value != "" {
		_ = s.queries.DeleteSessionByTokenHash(r.Context(), auth.HashSessionToken(cookie.Value))
	}
	raw, hash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, "create session token", err)
		return false
	}
	expires := time.Now().Add(s.sessionTTL)
	ua := pgtype.Text{}
	if v := strings.TrimSpace(r.UserAgent()); v != "" {
		if len(v) > 512 {
			v = v[:512]
		}
		ua = pgtype.Text{String: v, Valid: true}
	}
	if _, err := s.queries.CreateSession(r.Context(), db.CreateSessionParams{
		UserID:    user.ID,
		TokenHash: hash,
		ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true},
		UserAgent: ua,
	}); err != nil {
		s.internalError(w, r, "create session", err)
		return false
	}
	s.setSessionCookie(w, raw, expires)
	return true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, raw string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName,
		Value:    raw,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

// requireUser resolves the session cookie to a user, applying sliding
// expiry. It writes 401 (or 503 without a database) and returns ok=false.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
	if s.queries == nil {
		s.noDatabase(w, r)
		return db.User{}, db.Session{}, false
	}
	cookie, err := r.Cookie(s.cookieName)
	if err != nil || cookie.Value == "" {
		WriteUnauthorized(w, r, "a valid session is required")
		return db.User{}, db.Session{}, false
	}
	hash := auth.HashSessionToken(cookie.Value)
	session, err := s.queries.GetSessionByTokenHash(r.Context(), hash)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !auth.SessionTokenHashEqual(session.TokenHash, hash)) {
		WriteUnauthorized(w, r, "a valid session is required")
		return db.User{}, db.Session{}, false
	}
	if err != nil {
		s.internalError(w, r, "look up session", err)
		return db.User{}, db.Session{}, false
	}
	now := time.Now()
	if !session.ExpiresAt.Time.After(now) {
		_ = s.queries.DeleteSessionByTokenHash(r.Context(), hash)
		s.clearSessionCookie(w)
		WriteUnauthorized(w, r, "session expired")
		return db.User{}, db.Session{}, false
	}
	// Sliding expiry: extend when less than half the TTL remains.
	if session.ExpiresAt.Time.Sub(now) < s.sessionTTL/2 {
		expires := now.Add(s.sessionTTL)
		if updated, err := s.queries.UpdateSessionExpiry(r.Context(), db.UpdateSessionExpiryParams{
			ID:        session.ID,
			ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true},
		}); err == nil {
			session = updated
			s.setSessionCookie(w, cookie.Value, expires)
		}
	}
	user, err := s.queries.GetUser(r.Context(), session.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		WriteUnauthorized(w, r, "a valid session is required")
		return db.User{}, db.Session{}, false
	}
	if err != nil {
		s.internalError(w, r, "look up user", err)
		return db.User{}, db.Session{}, false
	}
	return user, session, true
}

func (s *Server) noDatabase(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, ProblemDetails{
		Status: http.StatusServiceUnavailable,
		Title:  "Service Unavailable",
		Detail: "database is not configured",
	})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, op string, err error) {
	s.logger.ErrorContext(r.Context(), "handler error", "op", op, "error", err)
	WriteInternalError(w, r)
}

func (s *Server) logEvent(r *http.Request, userID, notebookID pgtype.UUID, eventType string) {
	if err := events.Log(r.Context(), s.queries, userID, notebookID, eventType, nil); err != nil {
		s.logger.ErrorContext(r.Context(), "log event", "type", eventType, "error", err)
	}
}

// Signup implements POST /api/v1/auth/signup.
func (s *Server) Signup(w http.ResponseWriter, r *http.Request, _ SignupParams) {
	if s.queries == nil {
		s.noDatabase(w, r)
		return
	}
	var req SignupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	email, ok := normalizeEmail(string(req.Email))
	if !ok {
		WriteBadRequest(w, r, "a valid email is required")
		return
	}
	if allowed, retry := s.limiter.AllowSignup(s.clientIP(r), email); !allowed {
		s.rateLimited(w, r, retry)
		return
	}
	if !validPassword(req.Password) {
		WriteBadRequest(w, r, "password must be between 8 and 1024 characters")
		return
	}
	displayName := ""
	if req.DisplayName != nil {
		displayName = strings.TrimSpace(*req.DisplayName)
	}
	if len(displayName) > 100 {
		WriteBadRequest(w, r, "display_name must be at most 100 characters")
		return
	}
	if displayName == "" {
		displayName = strings.Split(email, "@")[0]
	}
	uiLanguage := "en"
	if req.UiLanguage != nil && strings.TrimSpace(*req.UiLanguage) != "" {
		uiLanguage = strings.TrimSpace(*req.UiLanguage)
	}
	if len(uiLanguage) > 35 {
		WriteBadRequest(w, r, "ui_language is too long")
		return
	}
	hash, err := auth.HashPassword(req.Password, s.passwordParams)
	if err != nil {
		s.internalError(w, r, "hash password", err)
		return
	}
	// Stage 0.4: generate the recovery-code set up front (plain codes
	// are returned exactly once below and never stored); the user and
	// the code hashes are inserted in ONE transaction so an account
	// can never exist without its codes (or vice versa). s.pool backs
	// s.queries whenever queries is non-nil (see NewServer).
	recoveryCodes, err := auth.GenerateRecoveryCodes()
	if err != nil {
		s.internalError(w, r, "generate recovery codes", err)
		return
	}
	if s.pool == nil {
		s.noDatabase(w, r)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		s.internalError(w, r, "begin signup", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	q := s.queries.WithTx(tx)
	user, err := q.CreateUser(r.Context(), db.CreateUserParams{
		Email:        email,
		PasswordHash: hash,
		DisplayName:  displayName,
		UiLanguage:   uiLanguage,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// Generic conflict: do not confirm which field collided.
			WriteProblem(w, r, ProblemDetails{
				Status: http.StatusConflict,
				Title:  "Conflict",
				Detail: "an account with these details already exists",
			})
			return
		}
		s.internalError(w, r, "create user", err)
		return
	}
	if err := insertRecoveryCodeSet(r.Context(), q, user.ID, recoveryCodes); err != nil {
		s.internalError(w, r, "insert recovery codes", err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.internalError(w, r, "commit signup", err)
		return
	}
	if !s.startSession(w, r, user) {
		return
	}
	s.logEvent(r, user.ID, pgtype.UUID{}, "user.signup")
	writeJSON(w, http.StatusCreated, SignupResponse{
		User:          toAPIUser(user),
		RecoveryCodes: recoveryCodes,
	})
}

// Login implements POST /api/v1/auth/login.
func (s *Server) Login(w http.ResponseWriter, r *http.Request, _ LoginParams) {
	if s.queries == nil {
		s.noDatabase(w, r)
		return
	}
	var req LoginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	email, _ := normalizeEmail(string(req.Email))
	if allowed, retry := s.limiter.AllowLogin(s.clientIP(r), email); !allowed {
		s.rateLimited(w, r, retry)
		return
	}
	invalid := func() {
		WriteUnauthorized(w, r, "invalid email or password")
	}
	if email == "" || req.Password == "" {
		_, _ = auth.VerifyPassword(req.Password, auth.DummyPasswordHash(s.passwordParams))
		invalid()
		return
	}
	user, err := s.queries.GetUserByEmail(r.Context(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		// Burn equivalent argon2id work so timing does not reveal
		// whether the account exists.
		_, _ = auth.VerifyPassword(req.Password, auth.DummyPasswordHash(s.passwordParams))
		invalid()
		return
	}
	if err != nil {
		s.internalError(w, r, "look up user by email", err)
		return
	}
	match, err := auth.VerifyPassword(req.Password, user.PasswordHash)
	if err != nil || !match {
		invalid()
		return
	}
	if !s.startSession(w, r, user) {
		return
	}
	s.logEvent(r, user.ID, pgtype.UUID{}, "user.login")
	writeJSON(w, http.StatusOK, toAPIUser(user))
}

// Logout implements POST /api/v1/auth/logout.
func (s *Server) Logout(w http.ResponseWriter, r *http.Request, _ LogoutParams) {
	_, session, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if err := s.queries.DeleteSessionByTokenHash(r.Context(), session.TokenHash); err != nil {
		s.internalError(w, r, "delete session", err)
		return
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// GetMe implements GET /api/v1/me.
func (s *Server) GetMe(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, toAPIUser(user))
}

// UpdateMe implements PATCH /api/v1/me.
func (s *Server) UpdateMe(w http.ResponseWriter, r *http.Request, _ UpdateMeParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req UpdateMeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	displayName := user.DisplayName
	if req.DisplayName != nil {
		displayName = strings.TrimSpace(*req.DisplayName)
		if displayName == "" || len(displayName) > 100 {
			WriteBadRequest(w, r, "display_name must be 1-100 characters")
			return
		}
	}
	uiLanguage := user.UiLanguage
	if req.UiLanguage != nil {
		uiLanguage = strings.TrimSpace(*req.UiLanguage)
		if uiLanguage == "" || len(uiLanguage) > 35 {
			WriteBadRequest(w, r, "ui_language must be 1-35 characters")
			return
		}
	}
	autoSummarize := user.AutoSummarize
	if req.AutoSummarize != nil {
		autoSummarize = *req.AutoSummarize
	}
	updated, err := s.queries.UpdateUser(r.Context(), db.UpdateUserParams{
		ID:            user.ID,
		DisplayName:   displayName,
		UiLanguage:    uiLanguage,
		AutoSummarize: autoSummarize,
	})
	if err != nil {
		s.internalError(w, r, "update user", err)
		return
	}
	writeJSON(w, http.StatusOK, toAPIUser(updated))
}
