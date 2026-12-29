// SPDX-License-Identifier: AGPL-3.0-only

package retrieval

import (
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// Context budgets (characters, roughly 4 chars/token). The on-device
// path (build plan Phase 5 / 11A) runs a small model in the browser,
// so it gets fewer, trimmed chunks; the default budget suits server
// models. Callers may override within [MinContextBudgetChars,
// MaxContextBudgetChars] at the HTTP layer.
const (
	DefaultContextBudgetChars  = 12000
	OnDeviceContextBudgetChars = 4000
	MinContextBudgetChars      = 500
	MaxContextBudgetChars      = 50000
	// OnDeviceMaxChunks caps context blocks on the on-device path
	// (Phase 11A: top 3-4 chunks, trimmed).
	OnDeviceMaxChunks = 4
	// QuoteChars is the citation quote length (Appendix C: first 200
	// characters of the chunk).
	QuoteChars = 200
	// SelectionQuoteChars caps a selection citation's quote (Phase 9):
	// the full selected passage up to 1000 characters, so the viewer
	// can mark it (no ellipsis — the quote must stay markable text).
	SelectionQuoteChars = 1000
)

// Citation is one entry of the Appendix C citation map: marker [N] in
// the assembled context resolves to this chunk/source.
type Citation struct {
	N           int
	ChunkID     pgtype.UUID
	SourceID    pgtype.UUID
	SourceTitle string
	Page        pgtype.Int4
	Quote       string
	// CharStart/CharEnd anchor the chunk in the source's extracted
	// text (Appendix C plus offsets, so the UI can scroll to and mark
	// the exact passage).
	CharStart int32
	CharEnd   int32
}

// SelectionCitation identifies a selected passage as a citation
// target (Phase 9 specific replying): the source it came from and
// where in that source it sits. The chunk is not a retrieved hit, so
// ChunkID stays the zero UUID; SourceID/Page/CharStart/CharEnd are
// what the viewer needs to mark the passage.
type SelectionCitation struct {
	SourceID    pgtype.UUID
	SourceTitle string
	Page        pgtype.Int4
	CharStart   int32
	CharEnd     int32
}

// ContextOptions controls AssembleContext.
type ContextOptions struct {
	// BudgetChars caps the assembled context length in runes;
	// 0 means DefaultContextBudgetChars.
	BudgetChars int
	// MaxChunks caps included blocks; 0 means all hits.
	MaxChunks int
	// SelectionText is the passage the user selected (specific
	// replying). Without SelectionCitation it is placed first,
	// unnumbered, as priority context and is not a citation target.
	SelectionText string
	// SelectionCitation, when present (and SelectionText non-empty),
	// makes the selection the numbered citation target [1] — see
	// AssembleContext. Nil keeps the unnumbered legacy behaviour.
	SelectionCitation *SelectionCitation
}

// AssembleContext renders hits as numbered source blocks in the
// Appendix A shape:
//
//	[1] (Source title, page 12)
//	chunk text
//
// Blocks are added in hit order until the budget runs out; a block
// that only partly fits is trimmed (rune-safe, ellipsis-marked) if at
// least MinContextBudgetChars/5 runes of it fit, otherwise assembly
// stops. The first block is always included (trimmed to the budget).
// The returned citations cover exactly the included blocks, numbered
// from 1 in order, so every [n] marker resolves to a real chunk.
// When opts.SelectionCitation is present the selected passage is
// block [1] (a citation with a zero ChunkID, its SourceID and offsets
// identifying the passage) and hits number from [2]; without an
// identity the selection stays the legacy unnumbered priority block.
func AssembleContext(hits []Hit, opts ContextOptions) (string, []Citation) {
	budget := opts.BudgetChars
	if budget <= 0 {
		budget = DefaultContextBudgetChars
	}
	maxChunks := opts.MaxChunks
	if maxChunks <= 0 || maxChunks > len(hits) {
		maxChunks = len(hits)
	}

	var b strings.Builder
	used := 0
	write := func(s string) {
		b.WriteString(s)
		used += len([]rune(s))
	}

	citations := make([]Citation, 0, maxChunks+1)

	if sel := strings.TrimSpace(opts.SelectionText); sel != "" {
		// The selection gets priority but at most half the budget, so
		// numbered sources still fit after it.
		if sc := opts.SelectionCitation; sc != nil && sc.SourceID.Valid {
			// Phase 9: the selection is citation target [1]; hits
			// number from [2]. The quote keeps the full passage
			// (up to SelectionQuoteChars runes, no ellipsis) so the
			// viewer can mark it.
			header := selectionHeader(sc) +
				"Selected passage (the user is asking about this passage):\n"
			allowance := budget/2 - len([]rune(header))
			if allowance < 0 {
				allowance = 0
			}
			write(header + trimRunes(sel, allowance) + "\n\n")
			quote := sel
			if runes := []rune(quote); len(runes) > SelectionQuoteChars {
				quote = string(runes[:SelectionQuoteChars])
			}
			citations = append(citations, Citation{
				N: 1,
				// Zero UUID (valid, so it serializes as
				// 00000000-0000-0000-0000-000000000000): the
				// selection is not a retrieved chunk.
				ChunkID:     pgtype.UUID{Valid: true},
				SourceID:    sc.SourceID,
				SourceTitle: sc.SourceTitle,
				Page:        sc.Page,
				Quote:       quote,
				CharStart:   sc.CharStart,
				CharEnd:     sc.CharEnd,
			})
		} else {
			header := "Selected passage (the user is asking about this passage):\n"
			allowance := budget/2 - len([]rune(header))
			if allowance < 0 {
				allowance = 0
			}
			write(header + trimRunes(sel, allowance) + "\n\n")
		}
	}
	for i := 0; i < maxChunks; i++ {
		h := hits[i]
		n := len(citations) + 1
		header := blockHeader(n, h)
		remaining := budget - used
		if remaining <= 0 && len(citations) > 0 {
			break
		}
		text := h.Text
		blockRunes := len([]rune(header)) + len([]rune(text)) + 2 // trailing \n\n
		if blockRunes > remaining {
			allowance := remaining - len([]rune(header)) - 2
			if len(citations) > 0 && allowance < MinContextBudgetChars/5 {
				break
			}
			if allowance < 0 {
				allowance = 0
			}
			text = trimRunes(text, allowance)
		}
		write(header + text + "\n\n")
		citations = append(citations, Citation{
			N:           n,
			ChunkID:     h.ChunkID,
			SourceID:    h.SourceID,
			SourceTitle: h.SourceTitle,
			Page:        h.Page,
			Quote:       trimRunes(h.Text, QuoteChars),
			CharStart:   h.CharStart,
			CharEnd:     h.CharEnd,
		})
	}
	return strings.TrimRight(b.String(), "\n"), citations
}

func selectionHeader(sc *SelectionCitation) string {
	if sc.Page.Valid {
		return fmt.Sprintf("[1] (%s, page %d)\n", sc.SourceTitle, sc.Page.Int32)
	}
	return fmt.Sprintf("[1] (%s)\n", sc.SourceTitle)
}

func blockHeader(n int, h Hit) string {
	if h.Page.Valid {
		return fmt.Sprintf("[%d] (%s, page %d)\n", n, h.SourceTitle, h.Page.Int32)
	}
	return fmt.Sprintf("[%d] (%s)\n", n, h.SourceTitle)
}

// trimRunes truncates s to at most max runes, marking truncation with
// an ellipsis inside the allowance. max <= 0 yields "".
func trimRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}
