// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
)

// ScrubString replaces every occurrence of each non-empty secret in s
// with "***". Secrets are matched longest-first. Use it before logging
// or returning any string that might echo upstream input.
func ScrubString(s string, secrets ...string) string {
	return scrubString(s, secrets...)
}

func scrubString(s string, secrets ...string) string {
	// Drop empties and near-empty fragments (a 1-char "secret" would
	// mangle every message; real credentials are far longer).
	active := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if len(secret) >= 4 {
			active = append(active, secret)
		}
	}
	if len(active) == 0 || s == "" {
		return s
	}
	sort.Slice(active, func(i, j int) bool { return len(active[i]) > len(active[j]) })
	for _, secret := range active {
		s = strings.ReplaceAll(s, secret, "***")
	}
	return s
}

// extractJSONMessage pulls a human message out of common upstream error
// bodies: {"error":{"message":...}}, {"message":...}, {"detail":...}.
// Returns "" when nothing recognisable is present.
func extractJSONMessage(body string) string {
	var doc struct {
		Message string `json:"message"`
		Detail  string `json:"detail"`
		Error   *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		return ""
	}
	if doc.Error != nil && doc.Error.Message != "" {
		return doc.Error.Message
	}
	if doc.Message != "" {
		return doc.Message
	}
	return doc.Detail
}

// scrubbingHandler decorates an slog.Handler, replacing registered
// secrets in the record message and every attribute value (including
// nested groups and error values) before the record is written.
type scrubbingHandler struct {
	next    slog.Handler
	secrets []string
}

var _ slog.Handler = (*scrubbingHandler)(nil)

// NewScrubbingLogger wraps base so the given secrets can never reach the
// log output through this logger. Secrets shorter than 4 bytes are
// ignored (see ScrubString). A nil base uses slog.Default().Handler().
func NewScrubbingLogger(base slog.Handler, secrets ...string) *slog.Logger {
	if base == nil {
		base = slog.Default().Handler()
	}
	active := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if len(secret) >= 4 {
			active = append(active, secret)
		}
	}
	sort.Slice(active, func(i, j int) bool { return len(active[i]) > len(active[j]) })
	return slog.New(&scrubbingHandler{next: base, secrets: active})
}

func (h *scrubbingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *scrubbingHandler) Handle(ctx context.Context, record slog.Record) error {
	if len(h.secrets) == 0 {
		return h.next.Handle(ctx, record)
	}
	scrubbed := record.Clone()
	scrubbed.Message = scrubString(scrubbed.Message, h.secrets...)
	attrs := make([]slog.Attr, 0, scrubbed.NumAttrs())
	scrubbed.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, h.scrubAttr(attr))
		return true
	})
	// Clone() copies the pre-formatted time/source fields; rebuild the
	// record so scrubbed attrs replace the originals.
	rebuilt := slog.NewRecord(scrubbed.Time, scrubbed.Level, scrubbed.Message, scrubbed.PC)
	for _, attr := range attrs {
		rebuilt.AddAttrs(attr)
	}
	return h.next.Handle(ctx, rebuilt)
}

func (h *scrubbingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	scrubbed := make([]slog.Attr, len(attrs))
	for i, attr := range attrs {
		scrubbed[i] = h.scrubAttr(attr)
	}
	return &scrubbingHandler{next: h.next.WithAttrs(scrubbed), secrets: h.secrets}
}

func (h *scrubbingHandler) WithGroup(name string) slog.Handler {
	return &scrubbingHandler{next: h.next.WithGroup(name), secrets: h.secrets}
}

func (h *scrubbingHandler) scrubAttr(attr slog.Attr) slog.Attr {
	value := attr.Value
	switch value.Kind() {
	case slog.KindString:
		return slog.String(attr.Key, scrubString(value.String(), h.secrets...))
	case slog.KindGroup:
		groupAttrs := value.Group()
		children := make([]slog.Attr, len(groupAttrs))
		for i, child := range groupAttrs {
			children[i] = h.scrubAttr(child)
		}
		return slog.Group(attr.Key, slogGroupToAny(children)...)
	case slog.KindAny:
		if err, ok := value.Any().(error); ok && err != nil {
			return slog.String(attr.Key, scrubString(err.Error(), h.secrets...))
		}
		if s, ok := value.Any().(string); ok {
			return slog.String(attr.Key, scrubString(s, h.secrets...))
		}
		// Fall through with the original value; non-string values
		// (numbers, bools, times) cannot contain a text secret.
		return attr
	default:
		return attr
	}
}

// slogGroupToAny converts attrs to the []any slog.Group accepts. Passing
// Attr values directly is supported by slog.Group, so this is identity.
func slogGroupToAny(attrs []slog.Attr) []any {
	out := make([]any, len(attrs))
	for i, attr := range attrs {
		out[i] = attr
	}
	return out
}
