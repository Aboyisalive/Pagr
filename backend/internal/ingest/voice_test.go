// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Phase 1C: a voice source extracts from its stored transcript —
// no sidecar, no audio parsing — so it chunks/embeds like text.
func TestExtractVoiceUsesStoredTranscript(t *testing.T) {
	svc := &Service{}
	src := db.Source{
		Type:       "voice",
		Transcript: pgtype.Text{String: "  Entropy increases.  ", Valid: true},
	}
	extracted, err := svc.extract(context.Background(), src)
	require.NoError(t, err)
	require.Len(t, extracted.Pages, 1)
	assert.Equal(t, 1, extracted.Pages[0].Page)
	assert.Equal(t, "Entropy increases.", extracted.Pages[0].Text)
	assert.Equal(t, 1, extracted.PageCount)
}

func TestExtractVoiceWithoutTranscriptFailsVisibly(t *testing.T) {
	svc := &Service{}
	for _, src := range []db.Source{
		{Type: "voice"},
		{Type: "voice", Transcript: pgtype.Text{String: "   ", Valid: true}},
	} {
		_, err := svc.extract(context.Background(), src)
		require.Error(t, err)
		var sidecarErr *SidecarError
		require.ErrorAs(t, err, &sidecarErr)
		assert.Equal(t, "invalid_document", sidecarErr.Code)
	}
}
