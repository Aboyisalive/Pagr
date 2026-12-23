// SPDX-License-Identifier: AGPL-3.0-only

// Package access is the single source of truth for per-notebook
// permissions (build plan section 2.2). Roles live in the
// notebook_access table; every notebook endpoint goes through Can.
package access

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Role is a per-notebook role from notebook_access.role.
type Role string

const (
	RoleOwner     Role = "owner"
	RoleMember    Role = "member"
	RoleRecipient Role = "recipient"
)

// Action is a notebook-scoped operation guarded by Can.
type Action string

const (
	ActionView         Action = "view"
	ActionUse          Action = "use"
	ActionEditNotes    Action = "edit_notes"
	ActionAddSource    Action = "add_source"
	ActionGenerate     Action = "generate"
	ActionManageAccess Action = "manage_access"
)

// AllRoles and AllActions enumerate the matrix dimensions (used by tests
// and by callers that need to iterate the full matrix).
var (
	AllRoles   = []Role{RoleOwner, RoleMember, RoleRecipient}
	AllActions = []Action{ActionView, ActionUse, ActionEditNotes, ActionAddSource, ActionGenerate, ActionManageAccess}
)

// Allowed reports whether role may perform action, implementing the
// build-plan matrix:
//
//	owner:     every action
//	member:    view, use, edit_notes, add_source, generate
//	recipient: view, use
//
// The empty role (no access row), an unknown role, and an unknown action
// are all denied.
func Allowed(role Role, action Action) bool {
	switch role {
	case RoleOwner:
		switch action {
		case ActionView, ActionUse, ActionEditNotes, ActionAddSource, ActionGenerate, ActionManageAccess:
			return true
		}
		return false
	case RoleMember:
		switch action {
		case ActionView, ActionUse, ActionEditNotes, ActionAddSource, ActionGenerate:
			return true
		}
		return false
	case RoleRecipient:
		switch action {
		case ActionView, ActionUse:
			return true
		}
		return false
	default:
		return false
	}
}

// Querier is the subset of the sqlc queries Can needs.
type Querier interface {
	GetNotebookAccess(ctx context.Context, arg db.GetNotebookAccessParams) (db.NotebookAccess, error)
}

// RoleFor returns the user's role on a notebook. found is false when the
// user has no access row (including when the notebook does not exist:
// access rows cascade away with their notebook, so the two cases are
// indistinguishable, which is exactly what the 404 behaviour needs).
func RoleFor(ctx context.Context, q Querier, userID, notebookID pgtype.UUID) (role Role, found bool, err error) {
	if q == nil {
		return "", false, errors.New("access: querier is required")
	}
	if !userID.Valid || !notebookID.Valid {
		return "", false, nil
	}
	row, err := q.GetNotebookAccess(ctx, db.GetNotebookAccessParams{
		NotebookID: notebookID,
		UserID:     userID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("access: lookup role: %w", err)
	}
	return Role(row.Role), true, nil
}

// Can reports whether userID may perform action on notebookID, resolving
// the role from notebook_access. It also returns the resolved role (empty
// when the user has no access) so callers can distinguish "no access"
// (respond 404, revealing nothing) from "access but insufficient role"
// (respond 403).
func Can(ctx context.Context, q Querier, userID, notebookID pgtype.UUID, action Action) (bool, Role, error) {
	role, found, err := RoleFor(ctx, q, userID, notebookID)
	if err != nil {
		return false, "", err
	}
	if !found {
		return false, "", nil
	}
	return Allowed(role, action), role, nil
}
