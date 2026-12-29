// SPDX-License-Identifier: AGPL-3.0-only

package retrieval

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func hit(chunk byte, title, text string, page int32) Hit {
	h := Hit{ChunkID: uuid(chunk), SourceID: uuid(9), SourceTitle: title, Text: text}
	if page > 0 {
		h.Page = pgtype.Int4{Int32: page, Valid: true}
	}
	return h
}

func TestAssembleContextNumberingAndCitations(t *testing.T) {
	hits := []Hit{
		hit(1, "Cells paper", "Mitochondria produce ATP.", 12),
		hit(2, "Notes", "Ribosomes build proteins.", 0),
	}
	ctx, citations := AssembleContext(hits, ContextOptions{})
	assert.Contains(t, ctx, "[1] (Cells paper, page 12)\nMitochondria produce ATP.")
	assert.Contains(t, ctx, "[2] (Notes)\nRibosomes build proteins.")
	require.Len(t, citations, 2)
	assert.Equal(t, 1, citations[0].N)
	assert.Equal(t, uuid(1), citations[0].ChunkID)
	assert.Equal(t, "Cells paper", citations[0].SourceTitle)
	assert.Equal(t, int32(12), citations[0].Page.Int32)
	assert.Equal(t, "Mitochondria produce ATP.", citations[0].Quote)
	assert.False(t, citations[1].Page.Valid)
}

func TestAssembleContextBudgetTrimsAndStops(t *testing.T) {
	long := strings.Repeat("word ", 400) // 2000 runes
	hits := []Hit{hit(1, "A", long, 1), hit(2, "B", long, 1), hit(3, "C", long, 1)}

	ctx, citations := AssembleContext(hits, ContextOptions{BudgetChars: 900})
	assert.LessOrEqual(t, len([]rune(ctx)), 900)
	require.NotEmpty(t, citations)
	assert.Less(t, len(citations), 3, "budget must exclude later blocks")
	assert.Contains(t, ctx, "…", "trimmed block is ellipsis-marked")
	// Citations cover exactly the included blocks.
	for i, c := range citations {
		assert.Equal(t, i+1, c.N)
		assert.Contains(t, ctx, "["+string(rune('0'+c.N))+"]")
	}
}

func TestAssembleContextSelectionFirstAndMaxChunks(t *testing.T) {
	hits := []Hit{hit(1, "A", "first", 1), hit(2, "B", "second", 1)}
	ctx, citations := AssembleContext(hits, ContextOptions{
		MaxChunks: 1, SelectionText: "the selected passage",
	})
	assert.True(t, strings.HasPrefix(ctx, "Selected passage"), ctx)
	assert.Contains(t, ctx, "the selected passage")
	assert.Contains(t, ctx, "[1] (A, page 1)")
	assert.NotContains(t, ctx, "second")
	require.Len(t, citations, 1)
}

func TestAssembleContextSelectionCitationNumbering(t *testing.T) {
	hits := []Hit{
		hit(1, "Cells paper", "Mitochondria produce ATP.", 12),
		hit(2, "Notes", "Ribosomes build proteins.", 0),
	}
	ctx, citations := AssembleContext(hits, ContextOptions{
		SelectionText: "the chosen passage",
		SelectionCitation: &SelectionCitation{
			SourceID:    uuid(9),
			SourceTitle: "Cells paper",
			Page:        pgtype.Int4{Int32: 12, Valid: true},
			CharStart:   10,
			CharEnd:     28,
		},
	})
	// Selection is numbered block [1]; hits number from [2].
	assert.True(t, strings.HasPrefix(ctx, "[1] (Cells paper, page 12)\n"+
		"Selected passage (the user is asking about this passage):\nthe chosen passage"), ctx)
	assert.Contains(t, ctx, "[2] (Cells paper, page 12)\nMitochondria produce ATP.")
	assert.Contains(t, ctx, "[3] (Notes)\nRibosomes build proteins.")
	require.Len(t, citations, 3)
	assert.Equal(t, 1, citations[0].N)
	assert.True(t, citations[0].ChunkID.Valid, "selection citation carries a valid zero chunk id")
	assert.Equal(t, "00000000-0000-0000-0000-000000000000", citations[0].ChunkID.String())
	assert.Equal(t, uuid(9), citations[0].SourceID)
	assert.Equal(t, "Cells paper", citations[0].SourceTitle)
	assert.Equal(t, int32(12), citations[0].Page.Int32)
	assert.Equal(t, "the chosen passage", citations[0].Quote)
	assert.Equal(t, int32(10), citations[0].CharStart)
	assert.Equal(t, int32(28), citations[0].CharEnd)
	assert.Equal(t, 2, citations[1].N)
	assert.Equal(t, uuid(1), citations[1].ChunkID)
	assert.Equal(t, 3, citations[2].N)
	assert.Equal(t, uuid(2), citations[2].ChunkID)
}

func TestAssembleContextSelectionCitationOnlyAndQuoteCap(t *testing.T) {
	long := strings.Repeat("a", 1200)
	ctx, citations := AssembleContext(nil, ContextOptions{
		SelectionText: long,
		SelectionCitation: &SelectionCitation{
			SourceID:    uuid(9),
			SourceTitle: "Cells paper",
			Page:        pgtype.Int4{Int32: 4, Valid: true},
			CharStart:   0,
			CharEnd:     1200,
		},
	})
	assert.Contains(t, ctx, "[1] (Cells paper, page 4)\nSelected passage")
	require.Len(t, citations, 1)
	assert.Equal(t, 1, citations[0].N)
	// Quote is the full passage capped at SelectionQuoteChars runes,
	// with no ellipsis (the viewer must be able to mark it verbatim).
	assert.Len(t, []rune(citations[0].Quote), SelectionQuoteChars)
	assert.NotContains(t, citations[0].Quote, "…")
}

func TestAssembleContextSelectionUnnumberedLegacy(t *testing.T) {
	hits := []Hit{hit(1, "A", "first", 1)}
	ctx, citations := AssembleContext(hits, ContextOptions{
		SelectionText: "the selected passage",
	})
	// No identity: legacy unnumbered priority block, hits start at [1]
	// and every citation is a real chunk.
	assert.True(t, strings.HasPrefix(ctx, "Selected passage"), ctx)
	assert.Contains(t, ctx, "[1] (A, page 1)\nfirst")
	require.Len(t, citations, 1)
	assert.Equal(t, 1, citations[0].N)
	assert.Equal(t, uuid(1), citations[0].ChunkID)
	assert.Equal(t, "first", citations[0].Quote)
}

func TestAssembleContextEmpty(t *testing.T) {
	ctx, citations := AssembleContext(nil, ContextOptions{})
	assert.Equal(t, "", ctx)
	assert.Empty(t, citations)
}
