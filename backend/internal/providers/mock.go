// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"strings"
)

// MockProvider is a deterministic in-memory Provider for tests (build
// plan section 8: no real provider calls in CI). With no Response set it
// echoes a fixed transformation of the last user message, word by word,
// so streaming, completion and cancellation behave identically across
// runs. Err, when set, is returned by every method (after Chat's
// synchronous validation) for error-path tests.
type MockProvider struct {
	Response string
	ModelID  string
	Err      error
}

var _ Provider = (*MockProvider)(nil)

func (m *MockProvider) Kind() ProviderKind { return KindOpenAIChat }

func (m *MockProvider) Capabilities() Capabilities {
	return Capabilities{Streaming: true, JSONSchema: true, ModelList: true, Free: true, MaxContext: 4096}
}

// mockText is the deterministic full response for req.
func (m *MockProvider) mockText(req ChatRequest) string {
	if m.Response != "" {
		return m.Response
	}
	last := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != RoleAssistant {
			last = req.Messages[i].Content
			break
		}
	}
	if last == "" {
		return "hello from mock"
	}
	return "mock reply: " + last
}

func (m *MockProvider) modelID(req ChatRequest) string {
	if req.Model != "" {
		return req.Model
	}
	if m.ModelID != "" {
		return m.ModelID
	}
	return "mock-1"
}

// Chat streams the deterministic response one word at a time.
func (m *MockProvider) Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	text := m.mockText(req)
	out := make(chan StreamEvent, 16)
	go func() {
		defer close(out)
		words := strings.Fields(text)
		if len(words) == 0 {
			words = []string{text}
		}
		for i, word := range words {
			piece := word
			if i > 0 {
				piece = " " + word
			}
			if !sendStreamEvent(ctx, out, StreamEvent{Text: piece}) {
				sendStreamEvent(context.Background(), out, StreamEvent{Err: transportError(ctx.Err(), "")})
				return
			}
			if err := ctx.Err(); err != nil {
				sendStreamEvent(context.Background(), out, StreamEvent{Err: transportError(err, "")})
				return
			}
		}
		sendStreamEvent(ctx, out, StreamEvent{
			Done:  true,
			Usage: Usage{InputTokens: 3, OutputTokens: len(words)},
		})
	}()
	return out, nil
}

// Complete returns the deterministic response without streaming.
func (m *MockProvider) Complete(ctx context.Context, req ChatRequest) (*Completion, error) {
	if err := ctx.Err(); err != nil {
		return nil, transportError(err, "")
	}
	if m.Err != nil {
		return nil, m.Err
	}
	text := m.mockText(req)
	return &Completion{
		Text:  text,
		Model: m.modelID(req),
		Usage: Usage{InputTokens: 3, OutputTokens: len(strings.Fields(text))},
	}, nil
}

// ListModels returns the single deterministic mock model.
func (m *MockProvider) ListModels(ctx context.Context) ([]Model, error) {
	if err := ctx.Err(); err != nil {
		return nil, transportError(err, "")
	}
	if m.Err != nil {
		return nil, m.Err
	}
	id := m.ModelID
	if id == "" {
		id = "mock-1"
	}
	return []Model{{ID: id, Name: "Mock Model", Free: true, ContextLength: 4096}}, nil
}
