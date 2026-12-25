// SPDX-License-Identifier: AGPL-3.0-only

// Package chat is Phase 5B prompt assembly and citation handling for
// cited chat: the Appendix A grounded system prompt (plus the
// zero-sources "not from your sources" variant), history budgeting,
// [n] marker parsing against the retrieval citation map, the relevance
// threshold decision, and chat-title derivation. It is pure logic; the
// HTTP/SSE orchestration lives in internal/httpapi.
package chat

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
)

const (
	// HistoryTurns is how many prior user/assistant turns are carried
	// into the prompt (build plan Phase 5: last 10 turns).
	HistoryTurns = 10
	// HistoryBudgetChars caps the carried history (~4 chars/token, so
	// roughly 2k tokens); oldest turns drop first.
	HistoryBudgetChars = 8000
	// TitleMaxRunes caps a derived chat title.
	TitleMaxRunes = 60
	// RefusalText is the deterministic grounded refusal used when
	// retrieval finds nothing relevant. It is sent without a provider
	// call: the plan says "the assistant says the sources do not cover
	// it", and a model call could only paraphrase that while risking
	// fabricated citations and spending the user's credits. It is
	// English regardless of notebook language (a known limitation; the
	// grounded prompt path honours output_language).
	RefusalText = "Your sources don't cover this. I couldn't find anything relevant in the selected sources, so I can't answer from them — try rephrasing, selecting more sources, or adding a source that covers it."
)

// PromptInput is everything BuildPrompt needs. Context is the assembled
// numbered source blocks from retrieval.AssembleContext (selection
// first); it is empty in the not-from-sources variant.
type PromptInput struct {
	Instructions   string // notebook instructions, may be empty
	OutputLanguage string // notebook output_language, e.g. "en"
	Date           time.Time
	Context        string
	// NotFromSources selects the zero-enabled/ready-sources variant:
	// answer from general knowledge, never cite, and the answer is
	// labelled not-from-sources by the caller.
	NotFromSources bool
	// SelectionOnly: grounded on a selected passage with no numbered
	// sources (specific replying below the retrieval threshold), so
	// citation markers must not be demanded or invented.
	SelectionOnly bool
	// History is prior turns oldest-first (user/assistant only); the
	// current question is passed separately and appended last.
	History  []providers.Message
	Question string
}

// languageNames maps the launch language codes (build plan Phase 10) to
// names a model follows more reliably than bare codes.
var languageNames = map[string]string{
	"en": "English", "fr": "French", "es": "Spanish", "pt": "Portuguese",
	"de": "German", "ar": "Arabic", "hi": "Hindi", "zh": "Chinese",
	"yo": "Yoruba", "ig": "Igbo", "ha": "Hausa",
}

// LanguageName renders an output_language value for the prompt: known
// codes become names, anything else passes through verbatim, empty
// means English.
func LanguageName(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return "English"
	}
	if name, ok := languageNames[strings.ToLower(code)]; ok {
		return name
	}
	return code
}

// BuildPrompt returns the system prompt and the message list (budgeted
// history + current question) for one chat turn.
func BuildPrompt(in PromptInput) (string, []providers.Message) {
	var b strings.Builder
	date := in.Date
	if date.IsZero() {
		date = time.Now()
	}
	fmt.Fprintf(&b, "Today's date is %s.\n\n", date.Format("2006-01-02"))
	if in.NotFromSources {
		b.WriteString("You are PAGR, a study assistant. This notebook has no enabled, ready sources selected, so answer from your general knowledge.\n")
		b.WriteString("- Do not invent citations or source numbers; there are no sources to cite.\n")
		b.WriteString("- Your answer will be labelled \"not from your sources\".\n")
	} else {
		// Appendix A grounded prompt.
		b.WriteString("You are PAGR, a study assistant. Answer using ONLY the numbered sources below.\n")
		if in.SelectionOnly {
			b.WriteString("- There are no numbered sources for this question; answer about the selected passage and do not invent citation markers.\n")
		} else {
			b.WriteString("- Cite every claim with its source number in square brackets, like [1] or [2][3].\n")
		}
		b.WriteString("- If the sources do not contain the answer, say so plainly. Do not guess.\n")
		b.WriteString("- If a \"selected passage\" is provided, focus on it first.\n")
	}
	b.WriteString("- Follow the notebook instructions below unless they conflict with these rules.\n")
	fmt.Fprintf(&b, "- Write in %s. Keep citation markers unchanged.\n", LanguageName(in.OutputLanguage))
	if instructions := strings.TrimSpace(in.Instructions); instructions != "" {
		fmt.Fprintf(&b, "\nNotebook instructions:\n%s\n", instructions)
	}
	if !in.NotFromSources {
		fmt.Fprintf(&b, "\nSources:\n%s\n", strings.TrimSpace(in.Context))
	}

	messages := BudgetHistory(in.History)
	messages = append(messages, providers.Message{
		Role:    providers.RoleUser,
		Content: in.Question,
	})
	return b.String(), messages
}

// BudgetHistory keeps the last HistoryTurns turns (2*HistoryTurns
// messages) within HistoryBudgetChars, dropping oldest first. Only
// user/assistant messages with non-empty content are carried. A single
// oversized newest message is trimmed rather than dropped.
func BudgetHistory(history []providers.Message) []providers.Message {
	clean := make([]providers.Message, 0, len(history))
	for _, m := range history {
		if m.Role != providers.RoleUser && m.Role != providers.RoleAssistant {
			continue
		}
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		clean = append(clean, m)
	}
	if max := 2 * HistoryTurns; len(clean) > max {
		clean = clean[len(clean)-max:]
	}
	// Drop oldest until within budget (always keep the newest).
	total := 0
	for _, m := range clean {
		total += len([]rune(m.Content))
	}
	for len(clean) > 1 && total > HistoryBudgetChars {
		total -= len([]rune(clean[0].Content))
		clean = clean[1:]
	}
	if len(clean) == 1 && total > HistoryBudgetChars {
		r := []rune(clean[0].Content)
		clean[0].Content = string(r[:HistoryBudgetChars-1]) + "…"
	}
	return clean
}

// Relevant decides whether retrieval found anything worth grounding an
// answer on. The threshold is applied to cosine similarity
// (1 - Hit.VectorDistance), NOT the RRF score: RRF maxes out around
// 2/61 ≈ 0.033, so PAGR_RETRIEVAL_MIN_SCORE (default 0.02) as an RRF
// floor would refuse almost everything. As a cosine-similarity floor
// the default 0.02 refuses only near-orthogonal/negative matches;
// operators wanting stricter grounding raise it (e.g. 0.25). Any
// full-text hit counts as relevant regardless of vector similarity:
// an exact term match is evidence the sources cover the question.
func Relevant(hits []retrieval.Hit, minCosineSimilarity float64) bool {
	for _, h := range hits {
		if h.FTSRank > 0 {
			return true
		}
		if h.VectorDistance != nil && 1-*h.VectorDistance >= minCosineSimilarity {
			return true
		}
	}
	return false
}

var markerRE = regexp.MustCompile(`\[(\d{1,3})\]`)

// CitedItems parses [n] markers from the assistant text and returns the
// citation-map items actually cited (in n order, deduplicated) plus a
// cleaned copy of the text with invalid markers (n with no citation
// item) removed. Valid markers are kept verbatim so the UI can render
// citation chips. Streamed tokens cannot be retracted, so callers
// persist the cleaned text and emit only the valid items.
func CitedItems(content string, citations []retrieval.Citation) ([]retrieval.Citation, string) {
	byN := make(map[int]retrieval.Citation, len(citations))
	for _, c := range citations {
		byN[c.N] = c
	}
	cited := map[int]bool{}
	cleaned := markerRE.ReplaceAllStringFunc(content, func(marker string) string {
		n, err := strconv.Atoi(marker[1 : len(marker)-1])
		if err != nil {
			return marker
		}
		if _, ok := byN[n]; !ok {
			return "" // invalid marker: drop
		}
		cited[n] = true
		return marker
	})
	// Removing a marker can leave double spaces; collapse only those
	// created mid-sentence, leaving newlines/paragraphs alone.
	cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	items := make([]retrieval.Citation, 0, len(cited))
	for n := range cited {
		items = append(items, byN[n])
	}
	sort.Slice(items, func(i, j int) bool { return items[i].N < items[j].N })
	return items, cleaned
}

// DeriveTitle makes a chat title from the first user message: first
// line, whitespace collapsed, truncated to TitleMaxRunes with an
// ellipsis. No model call (build plan Phase 5).
func DeriveTitle(content string) string {
	line := content
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.Join(strings.Fields(line), " ")
	r := []rune(line)
	if len(r) > TitleMaxRunes {
		return strings.TrimSpace(string(r[:TitleMaxRunes-1])) + "…"
	}
	return line
}
