// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Password recovery via single-use recovery codes (Stage 0.4). These
// endpoints are self-scoped through requireUser (like the other account
// endpoints): a session can only ever touch its own codes, and the
// reset endpoint only ever touches the account matching email+code.
// Plain codes never touch the database, logs, or events — only their
// domain-separated SHA-256 hashes are stored.

// insertRecoveryCodeSet inserts the hashes of a freshly generated plain
// code set for userID using q (a transaction-scoped Queries at signup
// and regeneration).
func insertRecoveryCodeSet(ctx context.Context, q *db.Queries, userID pgtype.UUID, formatted []string) error {
	for _, code := range formatted {
		normalized, ok := auth.NormalizeRecoveryCode(code)
		if !ok {
			return fmt.Errorf("generated recovery code does not normalize")
		}
		if _, err := q.InsertRecoveryCode(ctx, db.InsertRecoveryCodeParams{
			UserID:   userID,
			CodeHash: auth.HashRecoveryCode(normalized),
		}); err != nil {
			return err
		}
	}
	return nil
}

// GetRecoveryCodes implements GET /api/v1/me/recovery-codes.
func (s *Server) GetRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	remaining, err := s.queries.CountUnusedRecoveryCodesByUser(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "count recovery codes", err)
		return
	}
	writeJSON(w, http.StatusOK, RecoveryCodeStatusResponse{Remaining: int(remaining)})
}

// GenerateRecoveryCodes implements POST /api/v1/me/recovery-codes: the
// current password must verify, then the unused set is replaced in one
// transaction (used codes stay as history). This is how pre-0.4 alpha
// users (who have no codes) obtain a set, and how a user rotates.
func (s *Server) GenerateRecoveryCodes(w http.ResponseWriter, r *http.Request, _ GenerateRecoveryCodesParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req GenerateRecoveryCodesRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if allowed, retry := s.limiter.AllowRecoveryGenerate(s.clientIP(r), user.Email); !allowed {
		s.rateLimited(w, r, retry)
		return
	}
	match, err := auth.VerifyPassword(req.Password, user.PasswordHash)
	if err != nil || !match {
		// Existing codes stay valid: nothing has been touched yet.
		WriteUnauthorized(w, r, "current password is incorrect")
		return
	}
	codes, err := auth.GenerateRecoveryCodes()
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
		s.internalError(w, r, "begin generate recovery codes", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	q := s.queries.WithTx(tx)
	if err := q.DeleteUnusedRecoveryCodesByUser(r.Context(), user.ID); err != nil {
		s.internalError(w, r, "delete unused recovery codes", err)
		return
	}
	if err := insertRecoveryCodeSet(r.Context(), q, user.ID, codes); err != nil {
		s.internalError(w, r, "insert recovery codes", err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.internalError(w, r, "commit generate recovery codes", err)
		return
	}
	s.logEvent(r, user.ID, pgtype.UUID{}, "user.recovery_codes_generated")
	writeJSON(w, http.StatusCreated, GenerateRecoveryCodesResponse{
		RecoveryCodes: codes,
		Remaining:     len(codes),
	})
}

// ResetPassword implements POST /api/v1/auth/reset-password. The
// new-password length is validated first (400, same rule as signup —
// this leaks nothing); every other failure — unknown email, malformed
// code, wrong code, already-used code — returns the identical 401
// problem body, with equivalent argon2id work burned on failure paths
// so timing does not reveal whether the account exists.
func (s *Server) ResetPassword(w http.ResponseWriter, r *http.Request, _ ResetPasswordParams) {
	if s.queries == nil {
		s.noDatabase(w, r)
		return
	}
	var req ResetPasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !validPassword(req.NewPassword) {
		WriteBadRequest(w, r, "password must be between 8 and 1024 characters")
		return
	}
	email, emailOK := normalizeEmail(string(req.Email))
	if allowed, retry := s.limiter.AllowRecoveryReset(s.clientIP(r), email); !allowed {
		s.rateLimited(w, r, retry)
		return
	}
	invalid := func() {
		_, _ = auth.VerifyPassword(req.NewPassword, auth.DummyPasswordHash(s.passwordParams))
		WriteUnauthorized(w, r, "invalid email or recovery code")
	}
	if !emailOK {
		invalid()
		return
	}
	normalized, codeOK := auth.NormalizeRecoveryCode(req.RecoveryCode)
	if !codeOK {
		invalid()
		return
	}
	user, err := s.queries.GetUserByEmail(r.Context(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		invalid()
		return
	}
	if err != nil {
		s.internalError(w, r, "look up user by email", err)
		return
	}
	if s.pool == nil {
		s.noDatabase(w, r)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		s.internalError(w, r, "begin reset password", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	q := s.queries.WithTx(tx)
	// Atomic single-use burn: no row means the code is wrong, already
	// used, or belonged to a replaced set. Roll back before answering
	// so the (unused) transaction does not linger.
	if _, err := q.BurnRecoveryCode(r.Context(), db.BurnRecoveryCodeParams{
		UserID:   user.ID,
		CodeHash: auth.HashRecoveryCode(normalized),
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = tx.Rollback(r.Context())
			invalid()
			return
		}
		s.internalError(w, r, "burn recovery code", err)
		return
	}
	hash, err := auth.HashPassword(req.NewPassword, s.passwordParams)
	if err != nil {
		s.internalError(w, r, "hash password", err)
		return
	}
	if _, err := q.UpdateUserPasswordHash(r.Context(), db.UpdateUserPasswordHashParams{
		ID:           user.ID,
		PasswordHash: hash,
	}); err != nil {
		s.internalError(w, r, "update password hash", err)
		return
	}
	// Remaining unused codes stay valid; all sessions are revoked.
	if err := q.DeleteSessionsByUser(r.Context(), user.ID); err != nil {
		s.internalError(w, r, "delete sessions", err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.internalError(w, r, "commit reset password", err)
		return
	}
	s.clearSessionCookie(w)
	s.logEvent(r, user.ID, pgtype.UUID{}, "user.password_reset")
	w.WriteHeader(http.StatusNoContent)
}
