// SPDX-License-Identifier: AGPL-3.0-only

package chat_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Aboyisalive/Pagr/backend/internal/chat"
)

func TestNormalizeLanguage(t *testing.T) {
	for input, want := range map[string]string{
		"en": "en", "EN": "en", "English": "en", " french ": "fr",
		"Yoruba": "yo", "ig": "ig", "Hausa": "ha", "zh": "zh", "Chinese": "zh",
	} {
		code, ok := chat.NormalizeLanguage(input)
		assert.True(t, ok, input)
		assert.Equal(t, want, code, input)
	}
	for _, input := range []string{"", "  ", "klingon", "en-US", "e"} {
		_, ok := chat.NormalizeLanguage(input)
		assert.False(t, ok, input)
	}
	assert.Len(t, chat.Languages, 11)
}

func TestLanguageOrDefault(t *testing.T) {
	assert.Equal(t, "yo", chat.LanguageOrDefault("yo"))
	assert.Equal(t, "fr", chat.LanguageOrDefault("French"))
	assert.Equal(t, "en", chat.LanguageOrDefault(""))
	assert.Equal(t, "en", chat.LanguageOrDefault("some legacy value"))
	assert.Equal(t, "Yoruba", chat.LanguageName("yo"))
	assert.Equal(t, "English", chat.LanguageName(""))
}
