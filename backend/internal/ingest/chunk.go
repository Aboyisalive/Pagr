// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Chunk sizing (build plan Phase 4): parents are ~800 tokens approximated
// as 3,200 chars, 15% overlap. Parents are citation/context units only
// and are never embedded directly: the embedding model truncates inputs
// at 128 tokens (sidecar/README.md), so each parent is sliced into child
// sub-chunks (see ChildTargetChars) and only the children are embedded.
const (
	ChunkTargetChars = 3200
	ChunkOverlap     = 480 // 15% of target
)

// Child sizing: ~450 chars targets at most ~110 tokens of typical
// English (measured against the embedder's own Unigram tokenizer vocab
// from sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2,
// whose post-processor enforces a 128-token cap including <s>/</s>:
// 450-char windows of typical English study prose measured 93-107
// tokens, i.e. safely under both the 110 target and the 128 cap),
// which keeps every child fully inside the embedder's window.
const (
	ChildTargetChars  = 450
	ChildOverlapChars = 68 // ~15% of target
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

// ChildChunk is one embedded sub-chunk of a parent Chunk. CharStart and
// CharEnd are absolute byte offsets into the same extracted text the
// parent anchors into (the parent's full text), so a child anchor slices
// the exact text that was embedded and also locates it inside its parent.
type ChildChunk struct {
	Text       string
	ChildIndex int
	CharStart  int
	CharEnd    int
}

// SliceChildren slices a parent chunk's text into child sub-chunks of at
// most ChildTargetChars with ~15% overlap, preferring paragraph, then
// sentence boundaries (the same splitPoint preference as ChunkPages).
// Slicing is in the parent text's local coordinates translated by the
// parent's CharStart, so the children jointly cover the parent's whole
// [CharStart, CharEnd) range: consecutive children overlap, and there
// are no gaps beyond trimmed whitespace.
func SliceChildren(parent Chunk) []ChildChunk {
	text := parent.Text
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var children []ChildChunk
	start := 0
	for start < len(text) {
		for start < len(text) && isSpace(text[start]) {
			start++
		}
		if start >= len(text) {
			break
		}
		end := start + ChildTargetChars
		if end >= len(text) {
			end = len(text)
		} else {
			end = splitPoint(text, start, end)
			// A hard-limit cut (no boundary in the back half) may land
			// mid-rune; back off to a rune boundary.
			for end > start && end < len(text) && !utf8.RuneStart(text[end]) {
				end--
			}
			if end <= start {
				end = min(start+ChildTargetChars, len(text))
			}
		}
		raw := text[start:end]
		lead := len(raw) - len(strings.TrimLeftFunc(raw, unicode.IsSpace))
		body := strings.TrimRightFunc(raw[lead:], unicode.IsSpace)
		if body != "" {
			localStart := start + lead
			children = append(children, ChildChunk{
				Text:       body,
				ChildIndex: len(children),
				CharStart:  parent.CharStart + localStart,
				CharEnd:    parent.CharStart + localStart + len(body),
			})
		}
		if end >= len(text) {
			break
		}
		next := end - ChildOverlapChars
		if next <= start {
			next = end
		}
		start = next
	}
	return children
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
