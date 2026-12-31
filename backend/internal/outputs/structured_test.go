// SPDX-License-Identifier: AGPL-3.0-only

package outputs_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

func flashcardJSON(n int) string {
	var b strings.Builder
	b.WriteString(`{"items":[`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"type":"flashcard","prompt":"Question %d?","answer":"Answer %d","citations":[1]}`, i+1, i+1)
	}
	b.WriteString(`]}`)
	return b.String()
}

const validQuiz = `{"items":[
 {"type":"multiple_choice","prompt":"What do mitochondria produce?","choices":["ATP","DNA","RNA"],"correct_index":0,"explanation":"Mitochondria produce ATP [1].","citations":[1]},
 {"type":"short_answer","prompt":"What captures light?","answer":"Chlorophyll","explanation":"Chlorophyll absorbs light [2].","citations":[2]}
]}`

func TestParseStructuredFlashcards(t *testing.T) {
	items, err := outputs.ParseStructured("flashcards", flashcardJSON(4), 4, 2)
	require.NoError(t, err)
	assert.Len(t, items, 4)
	// Code-fenced JSON is unwrapped, then validated the same way.
	items, err = outputs.ParseStructured("flashcards", "```json\n"+flashcardJSON(2)+"\n```", 2, 2)
	require.NoError(t, err)
	assert.Len(t, items, 2)
}

func TestParseStructuredQuiz(t *testing.T) {
	items, err := outputs.ParseStructured("quiz", validQuiz, 2, 2)
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "ATP", items[0].Answer, "MCQ answer is the correct choice text")
	require.NotNil(t, items[0].CorrectIndex)
	assert.Equal(t, 0, *items[0].CorrectIndex)
}

func TestParseStructuredRejects(t *testing.T) {
	cases := []struct {
		name string
		kind string
		raw  string
		want int
	}{
		{"not json", "flashcards", "here are your cards", 4},
		{"too few", "flashcards", flashcardJSON(1), 4},
		{"too many", "flashcards", flashcardJSON(5), 4},
		{"unknown field", "flashcards", `{"items":[{"type":"flashcard","prompt":"Q?","answer":"A","citations":[1],"extra":1},{"type":"flashcard","prompt":"Q2?","answer":"A","citations":[1]}]}`, 2},
		{"no citation", "flashcards", `{"items":[{"type":"flashcard","prompt":"Q?","answer":"A","citations":[]},{"type":"flashcard","prompt":"Q2?","answer":"A","citations":[1]}]}`, 2},
		{"fabricated citation", "flashcards", `{"items":[{"type":"flashcard","prompt":"Q?","answer":"A","citations":[9]},{"type":"flashcard","prompt":"Q2?","answer":"A","citations":[1]}]}`, 2},
		{"repeated prompt", "flashcards", `{"items":[{"type":"flashcard","prompt":"Q?","answer":"A","citations":[1]},{"type":"flashcard","prompt":"q?","answer":"B","citations":[1]}]}`, 2},
		{"empty answer", "flashcards", `{"items":[{"type":"flashcard","prompt":"Q?","answer":"","citations":[1]},{"type":"flashcard","prompt":"Q2?","answer":"A","citations":[1]}]}`, 2},
		{"mcq correct out of range", "quiz", `{"items":[{"type":"multiple_choice","prompt":"Q?","choices":["a","b","c"],"correct_index":3,"explanation":"e","citations":[1]},{"type":"short_answer","prompt":"Q2?","answer":"a","explanation":"e","citations":[1]}]}`, 2},
		{"mcq repeated choice", "quiz", `{"items":[{"type":"multiple_choice","prompt":"Q?","choices":["a","A","c"],"correct_index":0,"explanation":"e","citations":[1]},{"type":"short_answer","prompt":"Q2?","answer":"a","explanation":"e","citations":[1]}]}`, 2},
		{"quiz no explanation", "quiz", `{"items":[{"type":"short_answer","prompt":"Q?","answer":"a","explanation":"","citations":[1]},{"type":"short_answer","prompt":"Q2?","answer":"a","explanation":"e","citations":[1]}]}`, 2},
		{"flashcard in quiz", "quiz", flashcardJSON(2), 2},
		{"not a study kind", "summary", flashcardJSON(2), 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := outputs.ParseStructured(tc.kind, tc.raw, tc.want, 2)
			assert.Error(t, err)
		})
	}
}

// scriptedProvider answers from a queue, recording prompts.
type scriptedProvider struct {
	providers.MockProvider
	answers []string
	calls   []providers.ChatRequest
}

func (f *scriptedProvider) Complete(_ context.Context, req providers.ChatRequest) (*providers.Completion, error) {
	f.calls = append(f.calls, req)
	text := f.answers[len(f.calls)-1]
	return &providers.Completion{Text: text, Model: "fake-1"}, nil
}

func TestGenerateStructuredOneCall(t *testing.T) {
	fake := &scriptedProvider{answers: []string{validQuiz}}
	res, err := outputs.Generate(context.Background(), fake, "fake-1", outputs.Request{
		Kind: "quiz", Language: "en", ItemCount: 2, Difficulty: "hard",
		Sections: []outputs.Section{
			{N: 1, SourceTitle: "Cells", Text: "Mitochondria produce ATP."},
			{N: 2, SourceTitle: "Plants", Text: "Chlorophyll absorbs light."},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Calls)
	assert.Len(t, res.Items, 2)
	assert.Contains(t, fake.calls[0].Messages[0].Content, "Difficulty: hard")
	assert.Contains(t, fake.calls[0].System, "ONLY a JSON object")
}

func TestGenerateStructuredRepairRetry(t *testing.T) {
	fake := &scriptedProvider{answers: []string{"not json at all", flashcardJSON(2)}}
	res, err := outputs.Generate(context.Background(), fake, "fake-1", outputs.Request{
		Kind: "flashcards", Language: "en", ItemCount: 2,
		Sections: []outputs.Section{{N: 1, SourceTitle: "Cells", Text: "Mitochondria produce ATP."}},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, res.Calls, "one repair retry")
	assert.Len(t, res.Items, 2)
	assert.Contains(t, fake.calls[1].Messages[0].Content, "failed validation")
}

func TestGenerateStructuredFailsAfterRepair(t *testing.T) {
	fake := &scriptedProvider{answers: []string{"nope", "still nope"}}
	_, err := outputs.Generate(context.Background(), fake, "fake-1", outputs.Request{
		Kind: "flashcards", Language: "en", ItemCount: 2,
		Sections: []outputs.Section{{N: 1, SourceTitle: "Cells", Text: "Mitochondria produce ATP."}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "after one repair retry")
	assert.Len(t, fake.calls, 2, "exactly one repair attempt, no quota burn")
}

func TestItemCaps(t *testing.T) {
	def, max, ok := outputs.ItemCaps("flashcards")
	assert.True(t, ok)
	assert.Equal(t, outputs.DefaultFlashcards, def)
	assert.Equal(t, outputs.MaxFlashcards, max)
	_, _, ok = outputs.ItemCaps("summary")
	assert.False(t, ok)
	assert.Less(t, outputs.OnDeviceItemCap("flashcards"), outputs.MaxFlashcards)
	assert.Less(t, outputs.OnDeviceItemCap("quiz"), outputs.MaxQuizItems)
}
