// SPDX-License-Identifier: AGPL-3.0-only

package chat

import "github.com/Aboyisalive/Pagr/backend/internal/languages"

// Language aliases keep the Phase 10 registry reachable from chat;
// the registry itself lives in the leaf languages package.
type Language = languages.Language

// Languages is the Phase 10 launch list (see languages.All).
var Languages = languages.All

// NormalizeLanguage maps a code or name to its stored code.
func NormalizeLanguage(input string) (string, bool) {
	return languages.Normalize(input)
}

// LanguageOrDefault resolves a stored output_language to a launch
// code, falling back to English for legacy values.
func LanguageOrDefault(stored string) string {
	return languages.OrDefault(stored)
}

// LanguageName renders an output_language value for the prompt.
func LanguageName(code string) string {
	return languages.Name(code)
}
