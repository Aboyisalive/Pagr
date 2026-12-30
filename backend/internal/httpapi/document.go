// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"path/filepath"
	"strings"
)

// documentFormats is the upload allowlist for type=document sources:
// Word and LibreOffice Writer formats, Markdown/plain text, HTML,
// EPUB and XPS. The sidecar extractor supports exactly this set
// (sidecar/app/document.py); keep the two in step.
var documentFormats = map[string]string{
	".docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".docm":     "application/vnd.ms-word.document.macroEnabled.12",
	".dotx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.template",
	".dotm":     "application/vnd.ms-word.template.macroEnabled.12",
	".odt":      "application/vnd.oasis.opendocument.text",
	".ott":      "application/vnd.oasis.opendocument.text-template",
	".fodt":     "application/vnd.oasis.opendocument.text",
	".sxw":      "application/vnd.sun.xml.writer",
	".stw":      "application/vnd.sun.xml.writer.template",
	".uot":      "application/octet-stream",
	".doc":      "application/msword",
	".dot":      "application/msword",
	".docb":     "application/vnd.ms-word.document.macroEnabled.12",
	".wps":      "application/vnd.ms-works",
	".wpd":      "application/vnd.wordperfect",
	".lwp":      "application/vnd.lotus-wordpro",
	".abw":      "application/x-abiword",
	".zabw":     "application/x-abiword",
	".hwp":      "application/x-hwp",
	".hwpx":     "application/octet-stream",
	".pages":    "application/vnd.apple.pages",
	".cwk":      "application/octet-stream",
	".vor":      "application/octet-stream",
	".rtf":      "application/rtf",
	".md":       "text/markdown; charset=utf-8",
	".markdown": "text/markdown; charset=utf-8",
	".mdown":    "text/markdown; charset=utf-8",
	".mkd":      "text/markdown; charset=utf-8",
	".txt":      "text/plain; charset=utf-8",
	".text":     "text/plain; charset=utf-8",
	".html":     "text/html; charset=utf-8",
	".htm":      "text/html; charset=utf-8",
	".xhtml":    "application/xhtml+xml; charset=utf-8",
	".oth":      "text/html; charset=utf-8",
	".mhtml":    "multipart/related",
	".mht":      "multipart/related",
	".xml":      "application/xml; charset=utf-8",
	".epub":     "application/epub+zip",
	".xps":      "application/vnd.ms-xpsdocument",
	".oxps":     "application/oxps",
}

// documentExtension returns the lower-case extension of an uploaded
// filename, or "" when it is not a supported document format.
func documentExtension(filename string) string {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	if _, ok := documentFormats[ext]; !ok {
		return ""
	}
	return ext
}

var (
	zipMagic  = []byte{'P', 'K', 0x03, 0x04}
	oleMagic  = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}
	gzipMagic = []byte{0x1f, 0x8b}
	wpdMagic  = []byte{0xff, 'W', 'P', 'C'}
)

// validDocumentBytes is a cheap magic/structure sniff so obvious
// mismatches (an executable renamed .docx, HTML renamed .doc) are
// rejected at upload instead of failing ingestion later. The sidecar
// remains the authoritative parser and re-validates everything.
func validDocumentBytes(ext string, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	// Never accept executables/scripts whatever the extension claims.
	if bytes.HasPrefix(data, []byte("MZ")) || bytes.HasPrefix(data, []byte{0x7f, 'E', 'L', 'F'}) ||
		bytes.HasPrefix(data, []byte("#!")) {
		return false
	}
	switch ext {
	case ".docx", ".docm", ".dotx", ".dotm", ".docb", ".odt", ".ott", ".sxw", ".stw",
		".epub", ".xps", ".oxps", ".pages", ".hwpx":
		return bytes.HasPrefix(data, zipMagic)
	case ".doc", ".dot", ".wps", ".hwp":
		return bytes.HasPrefix(data, oleMagic)
	case ".zabw":
		return bytes.HasPrefix(data, gzipMagic)
	case ".wpd":
		return bytes.HasPrefix(data, wpdMagic)
	case ".rtf":
		return bytes.HasPrefix(bytes.TrimSpace(data), []byte(`{\rtf`))
	case ".md", ".markdown", ".mdown", ".mkd", ".txt", ".text",
		".html", ".htm", ".xhtml", ".oth", ".mhtml", ".mht", ".xml",
		".fodt", ".uot", ".abw":
		// Text formats: UTF-16/32 BOMs are fine, stray NULs are not.
		if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) ||
			bytes.HasPrefix(data, []byte{0x00, 0x00, 0xfe, 0xff}) {
			return true
		}
		return !bytes.Contains(data, []byte{0})
	default: // .lwp, .cwk, .vor — legacy formats the converter validates.
		return true
	}
}

// documentContentType maps a stored document filename to the download
// content type and extension for GET /sources/{id}/file.
func documentContentType(filename string) (string, string) {
	ext := documentExtension(filename)
	if ext == "" {
		return "application/octet-stream", ""
	}
	return documentFormats[ext], ext
}
