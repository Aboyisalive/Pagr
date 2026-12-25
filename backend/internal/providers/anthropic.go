// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// AnthropicVersion is the Messages API version header (verified against
// Anthropic's current docs, Dec 2026).
const AnthropicVersion = "2023-06-01"

// defaultAnthropicMaxTokens applies when ChatRequest.MaxTokens is 0;
// the Messages API requires an explicit max_tokens.
const defaultAnthropicMaxTokens = 4096

// AnthropicAdapter speaks the Messages API with SSE streaming, for
// personal Anthropic API keys (Advanced; AI plan section 5.5).
// Stream handling follows the documented event flow: message_start,
// content_block_delta (text_delta), message_delta (cumulative usage),
// message_stop, with ping ignored and mid-stream `error` events mapped.
type AnthropicAdapter struct {
	BaseURL      string
	APIKey       string
	DefaultModel string
	Headers      map[string]string
	HTTPClient   *http.Client
}

var _ Provider = (*AnthropicAdapter)(nil)

func (a *AnthropicAdapter) Kind() ProviderKind { return KindAnthropic }

func (a *AnthropicAdapter) Capabilities() Capabilities {
	// JSONSchema is false: the Messages API has no response_format-style
	// structured-output field this adapter can honour generically, so
	// JSONSchema requests fail loudly (unsupported_request) instead of
	// being silently ignored.
	return Capabilities{Streaming: true, JSONSchema: false, ModelList: true, Free: false, MaxContext: 0}
}

func (a *AnthropicAdapter) upstream() *upstreamClient {
	return &upstreamClient{
		baseURL:    strings.TrimSuffix(a.BaseURL, "/"),
		apiKey:     a.APIKey,
		headers:    a.Headers,
		httpClient: a.HTTPClient,
	}
}

// newAnthropicRequest builds a Messages request with x-api-key auth
// (not bearer) and the version header.
func (a *AnthropicAdapter) newAnthropicRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	up := a.upstream()
	req, err := up.newJSONRequest(ctx, method, path, body, false)
	if err != nil {
		return nil, err
	}
	if a.APIKey != "" {
		req.Header.Set("x-api-key", a.APIKey)
	}
	req.Header.Set("anthropic-version", AnthropicVersion)
	return req, nil
}

// messagesBody converts a ChatRequest to the Messages wire format:
// system text (request System plus any system-role messages) moves to
// the top-level `system` field; remaining turns are user/assistant.
func (a *AnthropicAdapter) messagesBody(req ChatRequest, model string, stream bool) (map[string]any, error) {
	if len(req.JSONSchema) > 0 {
		return nil, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: "anthropic adapter does not support JSONSchema requests",
		}
	}
	systemParts := []string{}
	if strings.TrimSpace(req.System) != "" {
		systemParts = append(systemParts, req.System)
	}
	messages := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := m.Role
		if role == "" {
			role = RoleUser
		}
		if role == RoleSystem {
			systemParts = append(systemParts, m.Content)
			continue
		}
		messages = append(messages, map[string]any{"role": role, "content": m.Content})
	}
	if len(messages) == 0 {
		return nil, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: "anthropic adapter requires at least one user or assistant message",
		}
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultAnthropicMaxTokens
	}
	body := map[string]any{
		"model":      model,
		"max_tokens": maxTokens,
		"messages":   messages,
		"stream":     stream,
	}
	if len(systemParts) > 0 {
		body["system"] = strings.Join(systemParts, "\n\n")
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	return body, nil
}

// anthropicErrorEvent maps a mid-stream error payload.
func (a *AnthropicAdapter) anthropicErrorEvent(errType, message string) error {
	code := ErrUpstreamError
	switch errType {
	case "authentication_error", "permission_error":
		code = ErrAuthFailed
	case "rate_limit_error":
		code = ErrRateLimited
	case "invalid_request_error":
		code = ErrUnsupportedRequest
	case "not_found_error":
		code = ErrModelUnavailable
	case "overloaded_error", "api_error":
		code = ErrUpstreamError
	}
	return &ProviderError{
		Code:    code,
		Message: truncate(scrubString(message, a.APIKey), 300),
	}
}

// Chat streams text deltas from content_block_delta events.
func (a *AnthropicAdapter) Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	model := resolveModel(req.Model, a.DefaultModel)
	if model == "" {
		return nil, noModelError()
	}
	body, err := a.messagesBody(req, model, true)
	if err != nil {
		return nil, err
	}
	up := a.upstream()
	httpReq, err := a.newAnthropicRequest(ctx, http.MethodPost, "/messages", body)
	if err != nil {
		return nil, err
	}
	resp, err := up.do(httpReq)
	if err != nil {
		return nil, err
	}
	out := make(chan StreamEvent, 16)
	go func() {
		defer close(out)
		defer func() { _ = resp.Body.Close() }()
		var usage Usage
		streamErr := readSSE(ctx, resp.Body, func(ev sseEvent) error {
			data := strings.TrimSpace(ev.Data)
			if data == "" {
				return nil
			}
			var raw struct {
				Type  string `json:"type"`
				Delta *struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
				Message *struct {
					Usage *struct {
						InputTokens  int `json:"input_tokens"`
						OutputTokens int `json:"output_tokens"`
					} `json:"usage"`
				} `json:"message"`
				Usage *struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
				Error *struct {
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &raw); err != nil {
				return fmt.Errorf("providers: decode anthropic event: %w", err)
			}
			switch raw.Type {
			case "content_block_delta":
				if raw.Delta != nil && raw.Delta.Type == "text_delta" && raw.Delta.Text != "" {
					if !sendStreamEvent(ctx, out, StreamEvent{Text: raw.Delta.Text}) {
						return ctx.Err()
					}
				}
			case "message_start":
				if raw.Message != nil && raw.Message.Usage != nil {
					usage.InputTokens = raw.Message.Usage.InputTokens
					usage.OutputTokens = raw.Message.Usage.OutputTokens
				}
			case "message_delta":
				// Usage here is cumulative output tokens.
				if raw.Usage != nil && raw.Usage.OutputTokens > 0 {
					usage.OutputTokens = raw.Usage.OutputTokens
					if raw.Usage.InputTokens > 0 {
						usage.InputTokens = raw.Usage.InputTokens
					}
				}
			case "message_stop":
				return errStreamDone
			case "ping":
				return nil
			case "error":
				if raw.Error != nil {
					return a.anthropicErrorEvent(raw.Error.Type, raw.Error.Message)
				}
				return &ProviderError{Code: ErrUpstreamError, Message: "anthropic stream error"}
			default:
				return nil
			}
			return nil
		})
		if isStreamDone(streamErr) {
			streamErr = nil
		}
		if streamErr != nil {
			if ctx.Err() != nil {
				streamErr = transportError(ctx.Err(), a.APIKey)
			}
			sendStreamEvent(context.Background(), out, StreamEvent{Err: streamErr})
			return
		}
		sendStreamEvent(ctx, out, StreamEvent{Done: true, Usage: usage})
	}()
	return out, nil
}

// Complete runs a non-streaming Messages request and joins text blocks.
func (a *AnthropicAdapter) Complete(ctx context.Context, req ChatRequest) (*Completion, error) {
	model := resolveModel(req.Model, a.DefaultModel)
	if model == "" {
		return nil, noModelError()
	}
	body, err := a.messagesBody(req, model, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := timedCtx(ctx, completeTimeout)
	defer cancel()
	up := a.upstream()
	httpReq, err := a.newAnthropicRequest(ctx, http.MethodPost, "/messages", body)
	if err != nil {
		return nil, err
	}
	resp, err := up.do(httpReq)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Model string `json:"model"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
		Error *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := decodeJSONBody(resp, &decoded, a.APIKey); err != nil {
		if ctx.Err() != nil {
			return nil, transportError(ctx.Err(), a.APIKey)
		}
		return nil, err
	}
	if decoded.Error != nil {
		return nil, a.anthropicErrorEvent(decoded.Error.Type, decoded.Error.Message)
	}
	var text strings.Builder
	for _, block := range decoded.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return &Completion{
		Text:  text.String(),
		Model: firstNonEmpty(decoded.Model, model),
		Usage: Usage{
			InputTokens:  decoded.Usage.InputTokens,
			OutputTokens: decoded.Usage.OutputTokens,
		},
	}, nil
}

// ListModels fetches GET /models ({data:[{id, display_name}]}).
func (a *AnthropicAdapter) ListModels(ctx context.Context) ([]Model, error) {
	ctx, cancel := timedCtx(ctx, listModelsTimeout)
	defer cancel()
	up := a.upstream()
	httpReq, err := a.newAnthropicRequest(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := up.do(httpReq)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := decodeJSONBody(resp, &decoded, a.APIKey); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(decoded.Data))
	for _, entry := range decoded.Data {
		if entry.ID == "" {
			continue
		}
		models = append(models, Model{
			ID:   entry.ID,
			Name: firstNonEmpty(entry.DisplayName, entry.ID),
		})
	}
	return models, nil
}
