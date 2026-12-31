// SPDX-License-Identifier: AGPL-3.0-only

package outputs

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// BudgetTokens is the hard per-call token budget for generation
// (prompt + context). Context is trimmed/batched to fit inside it
// with room for the template; no single provider call exceeds it.
const BudgetTokens = 8000

// promptReserveTokens covers the system prompt + task template, so
// the context budget is what remains of BudgetTokens.
const promptReserveTokens = 700

// charsPerToken is the rough budgeting ratio used across Pagr;
// exact tokenisation is model-specific.
const charsPerToken = 4

// maxReduceRounds caps map-reduce depth; after that the combined
// extracts are trimmed to budget rather than calling forever.
const maxReduceRounds = 3

// Section is one numbered chunk of source text. N is the global
// citation number; it survives map-reduce so the final body's [n]
// markers still point at the original chunk.
type Section struct {
	N           int
	SourceTitle string
	Text        string
	// Raw renders Text without a [n] header: map-reduce extracts,
	// whose points already carry their own citation markers.
	Raw bool
}

// Request is one generation: kind/language/focus plus the numbered
// sections from the selected sources (default: all ready sources).
type Request struct {
	Kind         string
	Language     string // stored code, e.g. "yo"
	Focus        string
	Instructions string // notebook instructions, may be empty
	Sections     []Section
	// ItemCount and Difficulty are the Stage 2 study options
	// (flashcards/quiz only; 0/"" mean the kind defaults).
	ItemCount  int
	Difficulty string
	// Budget overrides BudgetTokens in tests; 0 means the default.
	Budget int
}

// Result is the generated Markdown plus the model that produced it
// and how many provider calls it took (1 for a small notebook).
type Result struct {
	Body string
	// Items holds the validated structured items for flashcards/
	// quiz; Body is empty for those kinds.
	Items []StudyItem
	Model string
	Calls int
}

func approxTokens(text string) int {
	return (utf8.RuneCountInString(text) + charsPerToken - 1) / charsPerToken
}

func contextText(sections []Section) string {
	var b strings.Builder
	for _, sec := range sections {
		if sec.Raw {
			fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(sec.Text))
			continue
		}
		fmt.Fprintf(&b, "[%d] %s\n%s\n\n", sec.N, sec.SourceTitle, strings.TrimSpace(sec.Text))
	}
	return b.String()
}

func sectionsTokens(sections []Section) int {
	return approxTokens(contextText(sections))
}

// trimToTokens cuts text to roughly maxTokens, marking the cut.
func trimToTokens(text string, maxTokens int) string {
	runes := []rune(text)
	if len(runes) <= maxTokens*charsPerToken {
		return text
	}
	return strings.TrimSpace(string(runes[:maxTokens*charsPerToken])) + "…"
}

// batchSections groups consecutive sections (reading order, so a
// source's chunks stay together) into batches whose rendered
// context fits budget. A single oversized section is trimmed to
// fit rather than dropped.
func batchSections(sections []Section, budget int) [][]Section {
	var batches [][]Section
	var current []Section
	for _, sec := range sections {
		if sectionsTokens([]Section{sec}) > budget {
			sec.Text = trimToTokens(sec.Text, budget-approxTokens(sec.SourceTitle)-8)
		}
		if len(current) > 0 && sectionsTokens(append(current, sec)) > budget {
			batches = append(batches, current)
			current = nil
		}
		current = append(current, sec)
	}
	if len(current) > 0 {
		batches = append(batches, current)
	}
	return batches
}

// Generate runs one generation on provider/model. Small notebooks
// (context fits the budget) take exactly one provider call with the
// full text. Larger ones map-reduce: extract key points per batch
// of sections (per source, in reading order), then combine the
// extracts into the final call, reducing again if the extracts
// still overflow. The returned body is schema-validated.
func Generate(ctx context.Context, provider providers.Provider, model string, req Request) (Result, error) {
	if !ValidKind(req.Kind) {
		return Result{}, fmt.Errorf("outputs: unknown kind %q", req.Kind)
	}
	if len(req.Sections) == 0 {
		return Result{}, fmt.Errorf("outputs: no source sections")
	}
	budget := req.Budget
	if budget <= 0 {
		budget = BudgetTokens
	}
	contextBudget := budget - promptReserveTokens
	if contextBudget < 500 {
		contextBudget = 500
	}

	calls := 0
	complete := func(system, user string) (string, string, error) {
		calls++
		completion, err := provider.Complete(ctx, providers.ChatRequest{
			Model:  model,
			System: system,
			Messages: []providers.Message{
				{Role: providers.RoleUser, Content: user},
			},
		})
		if err != nil {
			return "", "", err
		}
		usedModel := model
		if completion.Model != "" {
			usedModel = completion.Model
		}
		return strings.TrimSpace(completion.Text), usedModel, nil
	}

	sections := req.Sections
	// Map-reduce until the context fits one final call. Each round
	// replaces batches of sections with their extracts; citation
	// numbers ride along in the extract text.
	for round := 0; sectionsTokens(sections) > contextBudget; round++ {
		if round >= maxReduceRounds {
			// Still overflowing after the round cap: trim the
			// combined context to budget instead of calling again.
			trimmed := trimToTokens(contextText(sections), contextBudget)
			sections = []Section{{Text: trimmed, Raw: true}}
			break
		}
		batches := batchSections(sections, contextBudget)
		extracts := make([]Section, 0, len(batches))
		for _, batch := range batches {
			system, user := buildExtractPrompt(req.Language, req.Focus, contextText(batch))
			text, _, err := complete(system, user)
			if err != nil {
				return Result{}, err
			}
			if text == "" {
				return Result{}, fmt.Errorf("outputs: provider returned an empty extract")
			}
			extracts = append(extracts, Section{Text: text, Raw: true})
		}
		sections = extracts
	}

	if IsStudyKind(req.Kind) {
		return generateStructured(req, sections, complete, &calls)
	}

	system, user := BuildPrompt(req.Kind, req.Language, req.Focus, req.Instructions, contextText(sections))
	body, usedModel, err := complete(system, user)
	if err != nil {
		return Result{}, err
	}
	if body == "" {
		return Result{}, fmt.Errorf("outputs: provider returned an empty generation")
	}
	if err := Validate(req.Kind, body); err != nil {
		return Result{}, err
	}
	return Result{Body: body, Model: usedModel, Calls: calls}, nil
}

// generateStructured is the Stage 2A final call: JSON-only prompt,
// server-side schema validation, exactly one repair retry on
// invalid output, then a clear failure. Invalid JSON is never
// returned (and therefore never stored). Citation numbers are
// checked against the sections the model was actually handed; after
// map-reduce the extracts keep the original [n] markers, so the cap
// is the highest section number, not the section count.
func generateStructured(req Request, sections []Section, complete func(system, user string) (string, string, error), calls *int) (Result, error) {
	def, max, _ := ItemCaps(req.Kind)
	want := req.ItemCount
	if want <= 0 {
		want = def
	}
	if want > max {
		want = max
	}
	maxCitation := 0
	for _, sec := range sections {
		if sec.N > maxCitation {
			maxCitation = sec.N
		}
	}
	// Map-reduce extracts are Raw with markers inline; scan them so
	// a citation that survived reduction stays valid.
	if maxCitation == 0 {
		for _, sec := range sections {
			for _, m := range markerRE.FindAllStringSubmatch(sec.Text, -1) {
				if n, err := strconv.Atoi(m[1]); err == nil && n > maxCitation {
					maxCitation = n
				}
			}
		}
	}

	system, user := BuildStructuredPrompt(req.Kind, req.Language, req.Focus,
		req.Difficulty, req.Instructions, contextText(sections), want)
	raw, usedModel, err := complete(system, user)
	if err != nil {
		return Result{}, err
	}
	items, verr := ParseStructured(req.Kind, raw, want, maxCitation)
	if verr != nil {
		// One repair retry, then fail clearly (Stage 2A).
		rsystem, ruser := buildRepairPrompt(req.Kind, want, raw, verr)
		raw2, model2, err := complete(rsystem, ruser)
		if err != nil {
			return Result{}, err
		}
		items, verr = ParseStructured(req.Kind, raw2, want, maxCitation)
		if verr != nil {
			return Result{}, fmt.Errorf("outputs: %s generation failed validation after one repair retry: %w", req.Kind, verr)
		}
		usedModel = model2
	}
	return Result{Items: items, Model: usedModel, Calls: *calls}, nil
}
