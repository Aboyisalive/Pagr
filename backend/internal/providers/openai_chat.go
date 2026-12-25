// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// OpenAIChatAdapter speaks the Chat Completions wire format with SSE
// streaming. It backs OpenRouter, Meta Muse Spark and personal
// OpenAI-compatible keys (AI plan section 4.2).
type OpenAIChatAdapter struct {
	BaseURL      string
	APIKey       string
	DefaultModel string
	Headers      map[string]string
	HTTPClient   *http.Client
}

var _ Provider = (*OpenAIChatAdapter)(nil)

func (a *OpenAIChatAdapter) Kind() ProviderKind { return KindOpenAIChat }

func (a *OpenAIChatAdapter) Capabilities() Capabilities {
	return Capabilities{Streaming: true, JSONSchema: true, ModelList: true, Free: false, MaxContext: 0}
}

func (a *OpenAIChatAdapter) upstream() *upstreamClient {
	return &upstreamClient{
		baseURL:    strings.TrimSuffix(a.BaseURL, "/"),
		apiKey:     a.APIKey,
		headers:    a.Headers,
		httpClient: a.HTTPClient,
	}
}

// chatMessage is the wire shape of one Chat Completions message.
type chatWireMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (a *OpenAIChatAdapter) wireMessages(req ChatRequest) []chatWireMessage {
	out := make([]chatWireMessage, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.System) != "" {
		out = append(out, chatWireMessage{Role: RoleSystem, Content: req.System})
	}
	for _, m := range req.Messages {
		role := m.Role
		if role == "" {
			role = RoleUser
		}
		out = append(out, chatWireMessage{Role: role, Content: m.Content})
	}
	return out
}

func (a *OpenAIChatAdapter) validateSchema(req ChatRequest) error {
	if len(req.JSONSchema) == 0 {
		return nil
	}
	if !json.Valid(req.JSONSchema) {
		return &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: "JSONSchema is not valid JSON",
		}
	}
	return nil
}

// Chat streams Chat Completions deltas. The final chunk's usage is
// requested via stream_options.include_usage where supported.
func (a *OpenAIChatAdapter) Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	model := resolveModel(req.Model, a.DefaultModel)
	if model == "" {
		return nil, noModelError()
	}
	if err := a.validateSchema(req); err != nil {
		return nil, err
	}
	body := map[string]any{
		"model":    model,
		"messages": a.wireMessages(req),
		"stream":   true,
		"stream_options": map[string]any{
			"include_usage": true,
		},
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if len(req.JSONSchema) > 0 {
		body["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "pagr_output",
				"schema": json.RawMessage(req.JSONSchema),
				"strict": true,
			},
		}
	}
	up := a.upstream()
	httpReq, err := up.newJSONRequest(ctx, http.MethodPost, "/chat/completions", body, true)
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
			if data == "[DONE]" {
				return errStreamDone
			}
			var chunk struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
				} `json:"choices"`
				Usage *struct {
					PromptTokens     int `json:"prompt_tokens"`
					CompletionTokens int `json:"completion_tokens"`
				} `json:"usage"`
				Error *struct {
					Message string `json:"message"`
					Code    string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				return fmt.Errorf("providers: decode chat chunk: %w", err)
			}
			if chunk.Error != nil {
				return &ProviderError{
					Code:    ErrUpstreamError,
					Message: truncate(scrubString(chunk.Error.Message, a.APIKey), 300),
				}
			}
			if chunk.Usage != nil {
				usage.InputTokens = chunk.Usage.PromptTokens
				usage.OutputTokens = chunk.Usage.CompletionTokens
			}
			for _, choice := range chunk.Choices {
				if choice.Delta.Content == "" {
					continue
				}
				if !sendStreamEvent(ctx, out, StreamEvent{Text: choice.Delta.Content}) {
					return ctx.Err()
				}
			}
			return nil
		})
		if streamErr == errStreamDone {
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

// Complete runs a non-streaming Chat Completions request.
func (a *OpenAIChatAdapter) Complete(ctx context.Context, req ChatRequest) (*Completion, error) {
	model := resolveModel(req.Model, a.DefaultModel)
	if model == "" {
		return nil, noModelError()
	}
	if err := a.validateSchema(req); err != nil {
		return nil, err
	}
	body := map[string]any{
		"model":    model,
		"messages": a.wireMessages(req),
		"stream":   false,
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if len(req.JSONSchema) > 0 {
		body["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "pagr_output",
				"schema": json.RawMessage(req.JSONSchema),
				"strict": true,
			},
		}
	}
	ctx, cancel := timedCtx(ctx, completeTimeout)
	defer cancel()
	up := a.upstream()
	httpReq, err := up.newJSONRequest(ctx, http.MethodPost, "/chat/completions", body, true)
	if err != nil {
		return nil, err
	}
	resp, err := up.do(httpReq)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Model string `json:"model"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := decodeJSONBody(resp, &decoded, a.APIKey); err != nil {
		return nil, err
	}
	if len(decoded.Choices) == 0 {
		return nil, &ProviderError{
			Code:    ErrUpstreamError,
			Message: "provider returned no choices",
		}
	}
	return &Completion{
		Text:  decoded.Choices[0].Message.Content,
		Model: firstNonEmpty(decoded.Model, model),
		Usage: Usage{
			InputTokens:  decoded.Usage.PromptTokens,
			OutputTokens: decoded.Usage.CompletionTokens,
		},
	}, nil
}

// ListModels fetches GET /models. OpenRouter pricing fields (when
// present) and `:free`/`openrouter/free` ids mark free models.
func (a *OpenAIChatAdapter) ListModels(ctx context.Context) ([]Model, error) {
	ctx, cancel := timedCtx(ctx, listModelsTimeout)
	defer cancel()
	up := a.upstream()
	httpReq, err := up.newJSONRequest(ctx, http.MethodGet, "/models", nil, true)
	if err != nil {
		return nil, err
	}
	resp, err := up.do(httpReq)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Data []struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			Pricing *struct {
				Prompt     string `json:"prompt"`
				Completion string `json:"completion"`
			} `json:"pricing"`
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
		free := strings.HasSuffix(entry.ID, ":free") || entry.ID == "openrouter/free"
		if entry.Pricing != nil && isZeroPrice(entry.Pricing.Prompt) && isZeroPrice(entry.Pricing.Completion) {
			free = true
		}
		models = append(models, Model{ID: entry.ID, Name: entry.ID, Free: free})
	}
	return models, nil
}

func isZeroPrice(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || s == "0" || s == "0.0" || s == "0.00"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// errStreamDone terminates an SSE loop on the OpenAI [DONE] sentinel.
var errStreamDone = fmt.Errorf("providers: stream done")

// isStreamDone is kept for adapters sharing the sentinel.
func isStreamDone(err error) bool { return err == errStreamDone }
