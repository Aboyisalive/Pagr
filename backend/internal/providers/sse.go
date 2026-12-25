// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// SSE streaming helpers shared by the adapters. The wire formats differ
// per upstream, but all are Server-Sent Events with `data:` JSON lines
// (OpenAI Chat Completions, OpenAI Responses, Anthropic Messages).

// maxSSELineBytes caps one SSE line so a hostile or broken upstream
// cannot OOM the reader.
const maxSSELineBytes = 1 << 20

// sseEvent is one dispatched SSE block.
type sseEvent struct {
	Event string // `event:` field, "" when absent
	Data  string // joined `data:` fields
}

// readSSE parses an SSE stream, invoking fn for each dispatched event.
// It returns nil at clean EOF. Context cancellation surfaces as the
// reader's error (wrapped upstream as transport_error).
func readSSE(ctx context.Context, r io.Reader, fn func(sseEvent) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxSSELineBytes)
	var eventName string
	var dataLines []string
	dispatch := func() error {
		if len(dataLines) == 0 && eventName == "" {
			return nil
		}
		ev := sseEvent{Event: eventName, Data: strings.Join(dataLines, "\n")}
		dataLines = nil
		eventName = ""
		return fn(ev)
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		switch {
		case line == "":
			if err := dispatch(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
			// Comment / keep-alive: ignore.
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case strings.HasPrefix(line, "event:"):
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		default:
			// Unknown fields (id:, retry:) are ignored per SSE spec.
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("providers: SSE line exceeds %d bytes", maxSSELineBytes)
		}
		return err
	}
	// Trailing event without a final blank line (some upstreams omit it
	// before [DONE]); dispatch whatever remains.
	return dispatch()
}

// sendStreamEvent posts ev unless ctx is done. Reports whether delivery
// happened; false means the consumer went away.
func sendStreamEvent(ctx context.Context, ch chan<- StreamEvent, ev StreamEvent) bool {
	select {
	case ch <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// readLimited reads up to limit+1 bytes (callers detect overflow).
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	return data, nil
}
