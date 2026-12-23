// SPDX-License-Identifier: AGPL-3.0-only

// Package events writes to the append-only events table (build plan
// section 2.2: study/behaviour data is per user and logged from day one).
package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Querier is the subset of the sqlc-generated queries that Log needs.
type Querier interface {
	CreateEvent(ctx context.Context, arg db.CreateEventParams) (db.Event, error)
}

// Log appends an event for userID. notebookID may be an invalid
// (pgtype.UUID{Valid:false}) value for events not tied to a notebook, and
// payload may be nil, in which case an empty JSON object is stored.
func Log(ctx context.Context, q Querier, userID, notebookID pgtype.UUID, eventType string, payload json.RawMessage) error {
	if q == nil {
		return fmt.Errorf("events: querier is required")
	}
	if eventType == "" {
		return fmt.Errorf("events: type is required")
	}
	if !userID.Valid {
		return fmt.Errorf("events: user_id is required")
	}
	if len(payload) == 0 {
		payload = json.RawMessage("{}")
	}
	if !json.Valid(payload) {
		return fmt.Errorf("events: payload is not valid JSON")
	}

	_, err := q.CreateEvent(ctx, db.CreateEventParams{
		UserID:     userID,
		NotebookID: notebookID,
		Type:       eventType,
		Payload:    payload,
	})
	if err != nil {
		return fmt.Errorf("events: insert %q: %w", eventType, err)
	}
	return nil
}
