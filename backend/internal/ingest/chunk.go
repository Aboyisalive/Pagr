// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import "strings"

// Chunk sizing (build plan Phase 4): ~800 tokens approximated as 3,200
// chars, 15% overlap. NOTE: the embedding model truncates inputs at 128
// tokens (sidecar/README.md), so the tail of a full chunk does not affect
// its vector; chunk size follows the plan and is revisited with retrieval
// tuning in Phase 5 rather than changed silently here.
const (
	ChunkTargetChars = 3200
	ChunkOverlap     = 480 // 15% of target
)

// Chunk is one anchored slice of extracted text.
type Chunk struct {
	Text      string
	Page      int
	CharStart int
	CharEnd   int
}

// ChunkPages chunks extracted pages. Anchors are byte offsets into
// Extracted.FullText() (pages joined by "\n\n"); Page is the page the
// chunk starts on. Splits prefer paragraph, then sentence boundaries.
func ChunkPages(pages []Page) []Chunk {
	full := Extracted{Pages: pages}.FullText()
	if strings.TrimSpace(full) == "" {
		return nil
	}
	// Page start offsets in full text.
	pageStarts := make([]int, len(pages))
	off := 0
	for i, p := range pages {
		pageStarts[i] = off
		off += len(p.Text) + 2
	}
	pageAt := func(pos int) int {
		page := 1
		for i, start := range pageStarts {
			if pos >= start {
				page = pages[i].Page
			}
		}
		return page
	}

	var chunks []Chunk
	start := 0
	for start < len(full) {
		// Skip leading whitespace so anchors land on real text.
		for start < len(full) && isSpace(full[start]) {
			start++
		}
		if start >= len(full) {
			break
		}
		end := start + ChunkTargetChars
		if end >= len(full) {
			end = len(full)
		} else {
			end = splitPoint(full, start, end)
		}
		text := strings.TrimSpace(full[start:end])
		if text != "" {
			// Adjust anchors for trimmed edges.
			lead := len(full[start:end]) - len(strings.TrimLeft(full[start:end], " \t\r\n"))
			chunks = append(chunks, Chunk{
				Text:      text,
				Page:      pageAt(start + lead),
				CharStart: start + lead,
				CharEnd:   start + lead + len(text),
			})
		}
		if end >= len(full) {
			break
		}
		next := end - ChunkOverlap
		if next <= start {
			next = end
		}
		start = next
	}
	return chunks
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

// splitPoint finds the best break at or before limit: last paragraph
// break, else last sentence end, else last space, else limit. Only
// breaks in the back half of the window count, so chunks stay near
// target size.
func splitPoint(s string, start, limit int) int {
	window := s[start:limit]
	floor := len(window) / 2
	if i := strings.LastIndex(window, "\n\n"); i >= floor {
		return start + i + 2
	}
	best := -1
	for _, sep := range []string{". ", "! ", "? ", ".\n", "!\n", "?\n"} {
		if i := strings.LastIndex(window, sep); i > best {
			best = i
		}
	}
	if best >= floor {
		return start + best + 2
	}
	if i := strings.LastIndexAny(window, " \t\n"); i >= floor {
		return start + i + 1
	}
	return limit
}
