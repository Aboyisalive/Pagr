// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/websearch"
)

func TestAnswerToDocFormattingAndFootnotes(t *testing.T) {
	var nb pgtype.UUID
	require.NoError(t, nb.Scan("00000000-0000-4000-8000-0000000000aa"))
	page := int32(4)
	doc, plain := answerToDoc(nb,
		"## Energy\n\nCells make **ATP** [1], confirmed [W1].\n\n- one\n- two\n\n> quoted\n\nUse `code` and [a link](https://example.com).",
		storedCitations{
			Items: []citationItemJSON{{
				N: 1, SourceID: "00000000-0000-4000-8000-0000000000bb",
				SourceTitle: "Cells paper", Page: &page,
				Quote: "Mitochondria produce ATP.",
			}},
			WebItems: []websearch.Result{{
				N: 1, Title: "Mitochondrion",
				URL: "https://en.wikipedia.org/wiki/Mitochondrion",
			}},
		})
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	s := string(raw)
	for _, want := range []string{
		`"type":"heading"`, `"type":"bold"`, `"type":"bulletList"`,
		`"type":"blockquote"`, `"type":"code"`,
		`"href":"https://example.com"`,
		// Source footnote links back into the notebook; web links out.
		`/app/notebooks/00000000-0000-4000-8000-0000000000aa?tab=sources`,
		`source=00000000-0000-4000-8000-0000000000bb`,
		`"href":"https://en.wikipedia.org/wiki/Mitochondrion"`,
		"Citations", "Cells paper",
	} {
		assert.Contains(t, s, want)
	}
	assert.True(t, strings.Contains(plain, "Citations\n[1] Cells paper · p. 4"))
	assert.Contains(t, plain, "[W1] Mitochondrion — https://en.wikipedia.org/wiki/Mitochondrion")
}

func TestAnswerToDocNoCitations(t *testing.T) {
	doc, plain := answerToDoc(pgtype.UUID{}, "Plain answer.", storedCitations{})
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "Citations")
	assert.Equal(t, "Plain answer.", plain)
}
