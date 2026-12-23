// SPDX-License-Identifier: AGPL-3.0-only

package access

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

func testUUID(b byte) pgtype.UUID {
	var id [16]byte
	for i := range id {
		id[i] = b + byte(i)
	}
	return pgtype.UUID{Bytes: id, Valid: true}
}

// TestAllowedMatrixExhaustive covers every role (including no role and an
// unknown role) against every action (including an unknown action).
func TestAllowedMatrixExhaustive(t *testing.T) {
	want := map[Role]map[Action]bool{
		RoleOwner: {
			ActionView: true, ActionUse: true, ActionEditNotes: true,
			ActionAddSource: true, ActionGenerate: true, ActionManageAccess: true,
		},
		RoleMember: {
			ActionView: true, ActionUse: true, ActionEditNotes: true,
			ActionAddSource: true, ActionGenerate: true, ActionManageAccess: false,
		},
		RoleRecipient: {
			ActionView: true, ActionUse: true, ActionEditNotes: false,
			ActionAddSource: false, ActionGenerate: false, ActionManageAccess: false,
		},
		"":          {},
		"superuser": {},
	}

	roles := append(append([]Role{}, AllRoles...), "", "superuser")
	actions := append(append([]Action{}, AllActions...), "delete_everything")

	for _, role := range roles {
		for _, action := range actions {
			expected := false
			if byAction, ok := want[role]; ok {
				expected = byAction[action]
			}
			assert.Equal(t, expected, Allowed(role, action), "role %q action %q", role, action)
		}
	}
}

type fakeQuerier struct {
	row db.NotebookAccess
	err error
}

func (f fakeQuerier) GetNotebookAccess(_ context.Context, _ db.GetNotebookAccessParams) (db.NotebookAccess, error) {
	return f.row, f.err
}

func TestCanWithRoles(t *testing.T) {
	ctx := context.Background()
	userID, notebookID := testUUID(1), testUUID(50)

	cases := []struct {
		name        string
		role        Role
		action      Action
		wantAllowed bool
	}{
		{"owner manages", RoleOwner, ActionManageAccess, true},
		{"owner views", RoleOwner, ActionView, true},
		{"member generates", RoleMember, ActionGenerate, true},
		{"member cannot manage", RoleMember, ActionManageAccess, false},
		{"recipient views", RoleRecipient, ActionView, true},
		{"recipient uses", RoleRecipient, ActionUse, true},
		{"recipient cannot generate", RoleRecipient, ActionGenerate, false},
		{"recipient cannot edit notes", RoleRecipient, ActionEditNotes, false},
		{"unknown action denied", RoleOwner, Action("explode"), false},
		{"unknown role denied", Role("root"), ActionView, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := fakeQuerier{row: db.NotebookAccess{
				NotebookID: notebookID, UserID: userID, Role: string(tc.role),
			}}
			allowed, role, err := Can(ctx, q, userID, notebookID, tc.action)
			require.NoError(t, err)
			assert.Equal(t, tc.wantAllowed, allowed)
			assert.Equal(t, tc.role, role)
		})
	}
}

func TestCanNoAccessRow(t *testing.T) {
	ctx := context.Background()
	q := fakeQuerier{err: pgx.ErrNoRows}

	allowed, role, err := Can(ctx, q, testUUID(1), testUUID(50), ActionView)
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Equal(t, Role(""), role)
}

func TestCanInvalidIDsAndErrors(t *testing.T) {
	ctx := context.Background()
	q := fakeQuerier{row: db.NotebookAccess{Role: "owner"}}

	// Invalid UUIDs are "no access", not an error.
	allowed, role, err := Can(ctx, q, pgtype.UUID{}, testUUID(50), ActionView)
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Equal(t, Role(""), role)

	allowed, _, err = Can(ctx, q, testUUID(1), pgtype.UUID{}, ActionView)
	require.NoError(t, err)
	assert.False(t, allowed)

	// Backend failures propagate.
	broken := fakeQuerier{err: errors.New("db down")}
	_, _, err = Can(ctx, broken, testUUID(1), testUUID(50), ActionView)
	assert.Error(t, err)

	_, _, err = Can(ctx, nil, testUUID(1), testUUID(50), ActionView)
	assert.Error(t, err)
}
