// SPDX-License-Identifier: AGPL-3.0-only

package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

type fakeQuerier struct {
	got db.CreateEventParams
	err error
}

func (f *fakeQuerier) CreateEvent(_ context.Context, arg db.CreateEventParams) (db.Event, error) {
	f.got = arg
	return db.Event{ID: arg.UserID}, f.err
}

func uuidPG(fill byte) pgtype.UUID {
	var b [16]byte
	for i := range b {
		b[i] = fill + byte(i)
	}
	return pgtype.UUID{Bytes: b, Valid: true}
}

func TestLog(t *testing.T) {
	userID := uuidPG(1)
	notebookID := uuidPG(42)
	fake := &fakeQuerier{}

	err := Log(context.Background(), fake, userID, notebookID, "note_created",
		json.RawMessage(`{"note_id":"x"}`))
	require.NoError(t, err)
	assert.Equal(t, userID, fake.got.UserID)
	assert.Equal(t, notebookID, fake.got.NotebookID)
	assert.Equal(t, "note_created", fake.got.Type)
	assert.JSONEq(t, `{"note_id":"x"}`, string(fake.got.Payload))
}

func TestLogNilNotebookAndPayload(t *testing.T) {
	fake := &fakeQuerier{}
	err := Log(context.Background(), fake, uuidPG(7), pgtype.UUID{}, "chat_message_sent", nil)
	require.NoError(t, err)
	assert.False(t, fake.got.NotebookID.Valid)
	assert.JSONEq(t, `{}`, string(fake.got.Payload))
}

func TestLogValidation(t *testing.T) {
	fake := &fakeQuerier{}
	ctx := context.Background()
	userID := uuidPG(7)

	assert.Error(t, Log(ctx, nil, userID, pgtype.UUID{}, "x", nil))
	assert.Error(t, Log(ctx, fake, userID, pgtype.UUID{}, "", nil))
	assert.Error(t, Log(ctx, fake, pgtype.UUID{}, pgtype.UUID{}, "x", nil))
	assert.Error(t, Log(ctx, fake, userID, pgtype.UUID{}, "x", json.RawMessage("{nope")))
}

func TestLogPropagatesError(t *testing.T) {
	fake := &fakeQuerier{err: errors.New("db down")}
	err := Log(context.Background(), fake, uuidPG(7), pgtype.UUID{}, "x", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "db down")
}
