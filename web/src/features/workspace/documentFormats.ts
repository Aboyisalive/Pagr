// SPDX-License-Identifier: AGPL-3.0-only
// Keep in step with the backend allowlist (httpapi/document.go) and
// the sidecar extractor (sidecar/app/document.py).
export const DOCUMENT_EXTENSIONS = [
  ".docx", ".docm", ".dotx", ".dotm", ".odt", ".ott", ".fodt",
  ".sxw", ".stw", ".uot", ".doc", ".dot", ".docb", ".wps", ".wpd",
  ".lwp", ".abw", ".zabw", ".hwp", ".hwpx", ".pages", ".cwk", ".vor",
  ".rtf", ".md", ".markdown", ".mdown", ".mkd", ".txt", ".text",
  ".html", ".htm", ".xhtml", ".oth", ".mhtml", ".mht", ".xml",
  ".epub", ".xps", ".oxps",
] as const;

export const UPLOAD_ACCEPT = ["application/pdf", ".pdf", ...DOCUMENT_EXTENSIONS].join(",");

