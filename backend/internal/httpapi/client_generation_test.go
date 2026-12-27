// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

func generationRow(text string) db.ListGenerationChunksRow {
	return db.ListGenerationChunksRow{
		ID:          pgtype.UUID{Bytes: [16]byte{1}, Valid: true},
		SourceID:    pgtype.UUID{Bytes: [16]byte{2}, Valid: true},
		SourceTitle: "Notes",
		Text:        text,
		Page:        pgtype.Int4{Int32: 3, Valid: true},
		CharStart:   10,
		CharEnd:     20,
	}
}

func TestAssembleGenerationContextCapsSectionsAndTotal(t *testing.T) {
	long := strings.Repeat("word ", 2000) // 10k runes, ~2500 tokens
	rows := []db.ListGenerationChunksRow{
		generationRow(long), generationRow(long), generationRow(long),
		generationRow(long), generationRow(long),
	}
	sections, citations, used := assembleGenerationContext(rows, 1800)
	// 500-token sections: three full plus a trimmed fourth.
	require.Len(t, sections, 4)
	assert.Len(t, citations, 4)
	assert.LessOrEqual(t, used, 1800)
	for i, section := range sections {
		assert.Equal(t, int32(i+1), section.N)
		assert.Equal(t, section.N, citations[i].N)
		assert.LessOrEqual(t, len([]rune(section.Text)), generationSectionTokens*charsPerToken+1)
		require.NotNil(t, section.Page)
		assert.Equal(t, int32(3), *section.Page)
	}
}

func TestAssembleGenerationContextSkipsEmpty(t *testing.T) {
	sections, citations, used := assembleGenerationContext(
		[]db.ListGenerationChunksRow{generationRow("  "), generationRow("Short text.")}, 1800)
	require.Len(t, sections, 1)
	assert.Len(t, citations, 1)
	assert.Equal(t, "Short text.", sections[0].Text)
	assert.Positive(t, used)
}
