// SPDX-License-Identifier: AGPL-3.0-only

package chat

import "strings"

// Language is one launch output language (build plan Phase 10): the
// stored code plus the name prompts use ("Write in {language}").
type Language struct {
	Code string
	Name string
}

// Languages is the Phase 10 launch list, in UI order. Notebook
// output_language, generation overrides, and chat overrides all store
// Code; prompts render Name and keep citation markers unchanged.
var Languages = []Language{
	{Code: "en", Name: "English"},
	{Code: "fr", Name: "French"},
	{Code: "es", Name: "Spanish"},
	{Code: "pt", Name: "Portuguese"},
	{Code: "de", Name: "German"},
	{Code: "ar", Name: "Arabic"},
	{Code: "hi", Name: "Hindi"},
	{Code: "zh", Name: "Chinese"},
	{Code: "yo", Name: "Yoruba"},
	{Code: "ig", Name: "Igbo"},
	{Code: "ha", Name: "Hausa"},
}

// NormalizeLanguage maps a user-supplied language (code or English
// name, any case, surrounding space ignored) to its stored code.
// ok is false for anything outside the launch list, including empty.
func NormalizeLanguage(input string) (code string, ok bool) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", false
	}
	for _, lang := range Languages {
		if strings.EqualFold(input, lang.Code) || strings.EqualFold(input, lang.Name) {
			return lang.Code, true
		}
	}
	return "", false
}

// LanguageOrDefault resolves a stored notebook output_language to a
// launch code. Legacy or free-text values outside the launch list
// fall back to English rather than failing generation or chat.
func LanguageOrDefault(stored string) string {
	if code, ok := NormalizeLanguage(stored); ok {
		return code
	}
	return "en"
}
