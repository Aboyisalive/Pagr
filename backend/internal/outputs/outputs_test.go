// SPDX-License-Identifier: AGPL-3.0-only

package outputs_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// fakeProvider records every call and answers extracts and final
// generations differently, like a real model following the prompt.
type fakeProvider struct {
	providers.MockProvider
	calls   []providers.ChatRequest
	final   string
	extract string
}

func (f *fakeProvider) Complete(_ context.Context, req providers.ChatRequest) (*providers.Completion, error) {
	f.calls = append(f.calls, req)
	text := f.final
	if strings.Contains(req.Messages[0].Content, "extract the key points") {
		text = f.extract
	}
	return &providers.Completion{Text: text, Model: "fake-1"}, nil
}

const validSummary = "## Overview\nCells convert energy [1] and plants capture light [2]. " +
	"This overview keeps going with enough words to pass the schema check for a summary output body.\n\n" +
	"## Key ideas\nMitochondria produce ATP [1]. Chlorophyll absorbs light [2]. " +
	"Both processes move energy through living systems in ways students must be able to explain clearly.\n\n" +
	"## Conclusion\nEnergy flow links the two sources together [1][2]."

func TestBuildPromptLanguageFocusStructure(t *testing.T) {
	system, user := outputs.BuildPrompt("study_guide", "yo", "exam traps", "be brief", "[1] Cells\nATP [1].")
	assert.Contains(t, system, "Write in Yoruba. Keep citation markers unchanged.")
	assert.Contains(t, system, "be brief")
	assert.Contains(t, user, "Task: write a study guide")
	assert.Contains(t, user, "Language: Yoruba")
	assert.Contains(t, user, "Focus: exam traps")
	for _, section := range []string{"Key concepts", "Glossary", "Review questions", "Things to revisit"} {
		assert.Contains(t, user, section)
	}
	// No focus line when focus is empty.
	_, user = outputs.BuildPrompt("faq", "fr", "", "", "[1] Cells\nATP.")
	assert.NotContains(t, user, "Focus:")
	assert.Contains(t, user, "8 to 15")
	_, user = outputs.BuildPrompt("briefing", "ha", "", "", "[1] Cells\nATP.")
	assert.Contains(t, user, "Executive summary")
	assert.Contains(t, user, "Open questions")
}

func TestValidate(t *testing.T) {
	require.NoError(t, outputs.Validate("summary", validSummary))
	assert.Error(t, outputs.Validate("summary", "Too short [1]."))
	assert.Error(t, outputs.Validate("summary", strings.Repeat("word ", 60))) // no citations
	assert.Error(t, outputs.Validate("summary", ""))

	guide := "## Àwọn èrò pàtàkì\nATP [1].\n## Àtòjọ ọ̀rọ̀\nATP: energy [1].\n" +
		"## Ìbéèrè àtúnyẹ̀wò\nKí ni ATP?\n## Ohun tí a ó tún wò\nEnergy flow [2]."
	require.NoError(t, outputs.Validate("study_guide", guide), "localized headings pass")
	assert.Error(t, outputs.Validate("study_guide", "## Only\nOne section [1]."))

	var faq strings.Builder
	for i := 0; i < 8; i++ {
		faq.WriteString("## What is ATP?\nEnergy currency [1].\n")
	}
	require.NoError(t, outputs.Validate("faq", faq.String()))
	assert.Error(t, outputs.Validate("faq", "## What is ATP?\nEnergy [1].\n"))
	faq.WriteString(strings.Repeat("## More?\nYes [1].\n", 8)) // 16 total
	assert.Error(t, outputs.Validate("faq", faq.String()))

	briefing := "# Energy\n## Executive summary\nCells [1].\n## Key points\n- ATP [1].\n## Open questions\nWhy [2]?"
	require.NoError(t, outputs.Validate("briefing", briefing))
	assert.Error(t, outputs.Validate("briefing", "## Executive summary\nCells [1].\n## Key points\n- ATP [1].\n## Open questions\nWhy?"))
	assert.Error(t, outputs.Validate("mindmap", validSummary))
}

func TestGenerateSmallNotebookOneCall(t *testing.T) {
	fake := &fakeProvider{final: validSummary}
	res, err := outputs.Generate(context.Background(), fake, "fake-1", outputs.Request{
		Kind: "summary", Language: "yo", Focus: "energy",
		Sections: []outputs.Section{
			{N: 1, SourceTitle: "Cells", Text: "Mitochondria produce ATP."},
			{N: 2, SourceTitle: "Plants", Text: "Chlorophyll absorbs light."},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Calls, "small notebook = fewest calls")
	require.Len(t, fake.calls, 1)
	assert.Contains(t, fake.calls[0].System, "Write in Yoruba")
	assert.Contains(t, fake.calls[0].Messages[0].Content, "[2] Plants")
}

func TestGenerateLargeNotebookMapReduceWithinBudget(t *testing.T) {
	// 6 sections of ~4000 chars (~1000 tokens) each: over a small
	// test budget, so generation must map-reduce.
	big := strings.Repeat("energy flows through cells and plants. ", 100)
	sections := make([]outputs.Section, 6)
	for i := range sections {
		sections[i] = outputs.Section{N: i + 1, SourceTitle: "Source", Text: big}
	}
	fake := &fakeProvider{
		final:   validSummary,
		extract: "- Mitochondria produce ATP [1].\n- Chlorophyll absorbs light [2].",
	}
	res, err := outputs.Generate(context.Background(), fake, "fake-1", outputs.Request{
		Kind: "summary", Language: "en", Sections: sections, Budget: 2000,
	})
	require.NoError(t, err)
	assert.Greater(t, res.Calls, 1, "large notebook map-reduces")
	for i, call := range fake.calls {
		tokens := (len([]rune(call.System)) + len([]rune(call.Messages[0].Content))) / 4
		assert.LessOrEqual(t, tokens, 2000, "call %d exceeds hard budget", i)
	}
	last := fake.calls[len(fake.calls)-1].Messages[0].Content
	assert.Contains(t, last, "[1]", "extracts keep citation markers into the combine call")
	assert.Contains(t, last, "Task: write a summary")
}

func TestGenerateRejectsInvalid(t *testing.T) {
	fake := &fakeProvider{final: "no citations, too short"}
	_, err := outputs.Generate(context.Background(), fake, "m", outputs.Request{
		Kind: "summary", Language: "en",
		Sections: []outputs.Section{{N: 1, SourceTitle: "S", Text: "text"}},
	})
	assert.Error(t, err, "schema-invalid body is an error, not a saved output")
	_, err = outputs.Generate(context.Background(), fake, "m", outputs.Request{Kind: "mindmap"})
	assert.Error(t, err)
}
