// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import "testing"

func TestDocumentExtensionAllowlist(t *testing.T) {
	for _, name := range []string{"a.docx", "a.DOC", "a.odt", "a.md", "a.txt", "a.rtf", "a.epub"} {
		if documentExtension(name) == "" {
			t.Errorf("%s should be supported", name)
		}
	}
	for _, name := range []string{"a.exe", "a.zip", "a.pdf", "noext", "a.docx.exe"} {
		if documentExtension(name) != "" {
			t.Errorf("%s should not be supported", name)
		}
	}
}

func TestValidDocumentBytes(t *testing.T) {
	cases := []struct {
		ext  string
		data []byte
		ok   bool
	}{
		{".docx", []byte{'P', 'K', 3, 4, 1}, true},
		{".docx", []byte("<html>not a docx</html>"), false},
		{".doc", []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}, true},
		{".doc", []byte("MZ executable"), false},
		{".md", []byte("# Cells\n"), true},
		{".md", []byte{'#', 0, 'x'}, false},
		{".txt", []byte{0xff, 0xfe, 'a', 0}, true},
		{".rtf", []byte(`{\rtf1 cells}`), true},
		{".rtf", []byte("cells"), false},
	}
	for _, tc := range cases {
		if got := validDocumentBytes(tc.ext, tc.data); got != tc.ok {
			t.Errorf("validDocumentBytes(%q, %q) = %v, want %v", tc.ext, tc.data, got, tc.ok)
		}
	}
}
