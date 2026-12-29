// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
)

// Phase 8: save a chat answer as a note. The note keeps the answer's
// formatting (markdown-lite -> ProseMirror JSON) and its citations as
// footnote links: source citations link back into the notebook's
// sources tab, web citations link out to the result URL. This
// replaces the Phase 7 client-side assembly, which dropped web
// citations and stored plain paragraphs only.

func logNoteEvent(r *http.Request, s *Server, userID, notebookID pgtype.UUID, eventType string, payload map[string]any) {
	raw, _ := json.Marshal(payload)
	// Best-effort, like source_added: a failed event insert must not
	// fail the note write the user already made.
	_ = events.Log(r.Context(), s.queries, userID, notebookID, eventType, raw)
}

type pmNode = map[string]any

func pmText(text string, marks ...pmNode) pmNode {
	node := pmNode{"type": "text", "text": text}
	if len(marks) > 0 {
		list := make([]any, len(marks))
		for i, m := range marks {
			list[i] = m
		}
		node["marks"] = list
	}
	return node
}

func pmLink(href string) pmNode {
	return pmNode{"type": "link", "attrs": pmNode{"href": href}}
}

var inlinePattern = regexp.MustCompile(
	"\\*\\*([^*]+)\\*\\*" + // **bold**
		"|\\*([^*\\n]+)\\*" + // *italic*
		"|`([^`\\n]+)`" + // `code`
		"|\\[([^\\]\\n]+)\\]\\((https?://[^)\\s]+)\\)") // [label](url)

// parseInline turns markdown-lite inline formatting into ProseMirror
// text nodes. Citation markers like [1] / [W1] stay literal text;
// the footnote list below the answer carries the links.
func parseInline(text string) []any {
	var out []any
	rest := text
	for len(rest) > 0 {
		loc := inlinePattern.FindStringSubmatchIndex(rest)
		if loc == nil {
			out = append(out, pmText(rest))
			break
		}
		if loc[0] > 0 {
			out = append(out, pmText(rest[:loc[0]]))
		}
		group := func(i int) string {
			if loc[2*i] < 0 {
				return ""
			}
			return rest[loc[2*i]:loc[2*i+1]]
		}
		switch {
		case group(1) != "":
			out = append(out, pmText(group(1), pmNode{"type": "bold"}))
		case group(2) != "":
			out = append(out, pmText(group(2), pmNode{"type": "italic"}))
		case group(3) != "":
			out = append(out, pmText(group(3), pmNode{"type": "code"}))
		case group(4) != "":
			out = append(out, pmText(group(4), pmLink(group(5))))
		}
		rest = rest[loc[1]:]
	}
	if len(out) == 0 {
		out = append(out, pmText(""))
	}
	return out
}

func pmBlock(kind string, content []any, attrs pmNode) pmNode {
	node := pmNode{"type": kind}
	if attrs != nil {
		node["attrs"] = attrs
	}
	if len(content) > 0 {
		node["content"] = content
	}
	return node
}

var (
	headingPattern  = regexp.MustCompile(`^(#{1,3})\s+(.*)$`)
	bulletPattern   = regexp.MustCompile(`^[-*]\s+(.*)$`)
	numberedPattern = regexp.MustCompile(`^\d+[.)]\s+(.*)$`)
	quotePattern    = regexp.MustCompile(`^>\s?(.*)$`)
)

// answerToDoc converts an assistant answer (markdown-lite) plus its
// stored citations into a TipTap/ProseMirror document and the
// matching plain_text copy (search + list previews).
func answerToDoc(notebookID pgtype.UUID, content string, stored storedCitations) (pmNode, string) {
	var blocks []any
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var paragraph []string
	var listKind string
	var listItems []any
	flushParagraph := func() {
		if len(paragraph) == 0 {
			return
		}
		var inline []any
		for i, line := range paragraph {
			if i > 0 {
				inline = append(inline, pmNode{"type": "hardBreak"})
			}
			inline = append(inline, parseInline(line)...)
		}
		blocks = append(blocks, pmBlock("paragraph", inline, nil))
		paragraph = nil
	}
	flushList := func() {
		if listKind == "" {
			return
		}
		blocks = append(blocks, pmBlock(listKind, listItems, nil))
		listKind, listItems = "", nil
	}
	addListItem := func(kind, text string) {
		flushParagraph()
		if listKind != kind {
			flushList()
			listKind = kind
		}
		item := pmBlock("listItem", []any{
			pmBlock("paragraph", parseInline(text), nil),
		}, nil)
		listItems = append(listItems, item)
	}

	inFence := false
	var fence []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inFence {
				blocks = append(blocks, pmBlock("codeBlock",
					[]any{pmText(strings.Join(fence, "\n"))}, nil))
				fence, inFence = nil, false
			} else {
				flushParagraph()
				flushList()
				inFence = true
			}
			continue
		}
		if inFence {
			fence = append(fence, line)
			continue
		}
		if trimmed == "" {
			flushParagraph()
			flushList()
			continue
		}
		if m := headingPattern.FindStringSubmatch(trimmed); m != nil {
			flushParagraph()
			flushList()
			blocks = append(blocks, pmBlock("heading", parseInline(m[2]),
				pmNode{"level": len(m[1])}))
			continue
		}
		if m := bulletPattern.FindStringSubmatch(trimmed); m != nil {
			addListItem("bulletList", m[1])
			continue
		}
		if m := numberedPattern.FindStringSubmatch(trimmed); m != nil {
			addListItem("orderedList", m[1])
			continue
		}
		if m := quotePattern.FindStringSubmatch(trimmed); m != nil {
			flushParagraph()
			flushList()
			blocks = append(blocks, pmBlock("blockquote", []any{
				pmBlock("paragraph", parseInline(m[1]), nil),
			}, nil))
			continue
		}
		flushList()
		paragraph = append(paragraph, trimmed)
	}
	if inFence && len(fence) > 0 {
		blocks = append(blocks, pmBlock("codeBlock",
			[]any{pmText(strings.Join(fence, "\n"))}, nil))
	}
	flushParagraph()
	flushList()
	if len(blocks) == 0 {
		blocks = append(blocks, pmBlock("paragraph", nil, nil))
	}

	plain := strings.TrimSpace(content)
	if len(stored.Items) > 0 || len(stored.WebItems) > 0 {
		blocks = append(blocks, pmBlock("heading",
			[]any{pmText("Citations")}, pmNode{"level": 2}))
		var items []any
		var plainLines []string
		for _, c := range stored.Items {
			label := fmt.Sprintf("[%d] ", c.N)
			href := fmt.Sprintf("/app/notebooks/%s?tab=sources&source=%s",
				notebookID.String(), c.SourceID)
			inline := []any{pmText(label), pmText(c.SourceTitle, pmLink(href))}
			line := label + c.SourceTitle
			if c.Page != nil {
				inline = append(inline, pmText(fmt.Sprintf(" · p. %d", *c.Page)))
				line += fmt.Sprintf(" · p. %d", *c.Page)
			}
			if c.Quote != "" {
				inline = append(inline, pmText(" — "+c.Quote))
				line += " — " + c.Quote
			}
			items = append(items, pmBlock("listItem", []any{
				pmBlock("paragraph", inline, nil),
			}, nil))
			plainLines = append(plainLines, line)
		}
		for _, w := range stored.WebItems {
			label := fmt.Sprintf("[W%d] ", w.N)
			inline := []any{pmText(label), pmText(w.Title, pmLink(w.URL)),
				pmText(" — " + w.URL)}
			items = append(items, pmBlock("listItem", []any{
				pmBlock("paragraph", inline, nil),
			}, nil))
			plainLines = append(plainLines, label+w.Title+" — "+w.URL)
		}
		blocks = append(blocks, pmBlock("bulletList", items, nil))
		plain += "\n\nCitations\n" + strings.Join(plainLines, "\n")
	}
	return pmNode{"type": "doc", "content": blocks}, plain
}

// SaveMessageAsNote implements POST /api/v1/messages/{id}/save-as-note.
func (s *Server) SaveMessageAsNote(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ SaveMessageAsNoteParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	msg, err := s.queries.GetMessage(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, r, "load message", err)
		return
	}
	chatRow, err := s.queries.GetChat(r.Context(), msg.ChatID)
	if err != nil || chatRow.UserID != user.ID {
		// Chats are per-user: a foreign message never leaks.
		WriteNotFound(w, r)
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(chatRow.NotebookID.Bytes), access.ActionEditNotes); !ok {
		return
	}
	if msg.Role != "assistant" {
		WriteBadRequest(w, r, "only an assistant answer can be saved as a note")
		return
	}
	title := "Saved answer"
	if r.ContentLength != 0 {
		var req SaveMessageAsNoteRequest
		if !decodeJSONLimit(w, r, &req, 16<<10) {
			return
		}
		if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
			title = *req.Title
		}
	}
	var stored storedCitations
	if len(msg.Citations) > 0 {
		_ = json.Unmarshal(msg.Citations, &stored)
	}
	content, plain := answerToDoc(chatRow.NotebookID, msg.Content, stored)
	raw, ok := validNoteFields(w, r, title, plain, content)
	if !ok {
		return
	}
	row, err := s.queries.CreateNote(r.Context(), db.CreateNoteParams{
		NotebookID: chatRow.NotebookID, AuthorID: user.ID, Title: title,
		Content: raw, PlainText: plain, FromMessageID: msg.ID,
	})
	if err != nil {
		s.internalError(w, r, "save message as note", err)
		return
	}
	logNoteEvent(r, s, user.ID, chatRow.NotebookID, "note_created", map[string]any{
		"note_id": row.ID.String(), "from_message_id": msg.ID.String(),
	})
	note, err := toAPINote(row)
	if err != nil {
		s.internalError(w, r, "encode note", err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}
