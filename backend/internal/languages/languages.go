// SPDX-License-Identifier: AGPL-3.0-only

// Package languages is the Phase 10 launch language registry: the
// stored codes and prompt names shared by notebook defaults,
// generation, and chat. It is a leaf package so chat, outputs, and
// httpapi can all use it without import cycles.
package languages

import "strings"

// Language is one launch output language: the stored code plus the
// name prompts use ("Write in {language}").
type Language struct {
	Code string
	Name string
}

// All is the Phase 10 launch list, in UI order. Notebook
// output_language, generation overrides, and chat overrides all
// store Code; prompts render Name and keep citation markers
// unchanged.
var All = []Language{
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

// Normalize maps a user-supplied language (code or English name, any
// case, surrounding space ignored) to its stored code. ok is false
// for anything outside the launch list, including empty.
func Normalize(input string) (code string, ok bool) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", false
	}
	for _, lang := range All {
		if strings.EqualFold(input, lang.Code) || strings.EqualFold(input, lang.Name) {
			return lang.Code, true
		}
	}
	return "", false
}

// OrDefault resolves a stored notebook output_language to a launch
// code. Legacy or free-text values outside the launch list fall
// back to English rather than failing generation or chat.
func OrDefault(stored string) string {
	if code, ok := Normalize(stored); ok {
		return code
	}
	return "en"
}

// Name renders a stored code for prompts: known codes become names,
// anything else passes through verbatim, empty means English.
func Name(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return "English"
	}
	for _, lang := range All {
		if strings.EqualFold(code, lang.Code) {
			return lang.Name
		}
	}
	return code
}
