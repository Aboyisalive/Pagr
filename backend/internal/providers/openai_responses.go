// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// OpenAIResponsesAdapter speaks the Responses API used by ChatGPT plan
// usage (Sign in with ChatGPT; the OAuth flow itself is Phase 3B).
//
// Verified against OpenAI's "Preview limitations" page (Dec 2026):
// requests must set store:false and stream:true, system text goes in
// `instructions` (explicit system-role input items are rejected), and
// fields including temperature, top_p, max_output_tokens, metadata,
// background and previous_response_id are unsupported and omitted here.
// The stream is processed through response.completed; a stream that
// ends without it is an error, never a silent success.
type OpenAIResponsesAdapter struct {
	BaseURL      string
	APIKey       string // ChatGPT-plan access token (secret)
	DefaultModel string
	Headers      map[string]string
	HTTPClient   *http.Client
}

var _ Provider = (*OpenAIResponsesAdapter)(nil)

func (a *OpenAIResponsesAdapter) Kind() ProviderKind { return KindOpenAIResponses }

func (a *OpenAIResponsesAdapter) Capabilities() Capabilities {
	// Free: usage counts against the user's ChatGPT plan, not per-token
	// API billing. JSONSchema via the Responses `text.format` field.
	return Capabilities{Streaming: true, JSONSchema: true, ModelList: true, Free: true, MaxContext: 0}
}

func (a *OpenAIResponsesAdapter) upstream() *upstreamClient {
	return &upstreamClient{
		baseURL:    strings.TrimSuffix(a.BaseURL, "/"),
		apiKey:     a.APIKey,
		headers:    a.Headers,
		httpClient: a.HTTPClient,
	}
}

// responsesRequest builds the preview-safe request body. Temperature and
// MaxTokens are deliberately stripped (unsupported in the preview); a
// JSONSchema request is honoured through text.format. System-role
// messages fold into instructions.
func (a *OpenAIResponsesAdapter) responsesRequest(req ChatRequest, model string) (map[string]any, error) {
	if len(req.JSONSchema) > 0 && !json.Valid(req.JSONSchema) {
		return nil, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: "JSONSchema is not valid JSON",
		}
	}
	instructions := strings.TrimSpace(req.System)
	type wireItem struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	input := make([]wireItem, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := m.Role
		if role == "" {
			role = RoleUser
		}
		if role == RoleSystem {
			if instructions != "" {
				instructions += "\n"
			}
			instructions += m.Content
			continue
		}
		content := m.Content
		input = append(input, wireItem{
			Type: "message",
			Role: role,
			Content: []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}{{Type: "input_text", Text: content}},
		})
	}
	body := map[string]any{
		"model":        model,
		"input":        input,
		"store":        false,
		"stream":       true,
		"instructions": instructions,
	}
	if len(req.JSONSchema) > 0 {
		body["text"] = map[string]any{
			"format": map[string]any{
				"type":   "json_schema",
				"name":   "pagr_output",
				"schema": json.RawMessage(req.JSONSchema),
				"strict": true,
			},
		}
	}
	return body, nil
}

// openResponses starts one streaming Responses call. Initial HTTP
// failures surface here (synchronously for Chat); the returned response
// body is owned by consumeResponses.
func (a *OpenAIResponsesAdapter) openResponses(ctx context.Context, req ChatRequest) (*http.Response, string, error) {
	model := resolveModel(req.Model, a.DefaultModel)
	if model == "" {
		return nil, "", noModelError()
	}
	body, err := a.responsesRequest(req, model)
	if err != nil {
		return nil, "", err
	}
	up := a.upstream()
	httpReq, err := up.newJSONRequest(ctx, http.MethodPost, "/responses", body, true)
	if err != nil {
		return nil, "", err
	}
	resp, err := up.do(httpReq)
	if err != nil {
		return nil, "", err
	}
	return resp, model, nil
}

// streamResponses runs one streaming Responses call, invoking emit for
// each text delta and returning the final usage. It fails unless the
// stream reaches response.completed.
func (a *OpenAIResponsesAdapter) streamResponses(ctx context.Context, req ChatRequest, emit func(text string) bool) (Usage, string, error) {
	resp, model, err := a.openResponses(ctx, req)
	if err != nil {
		return Usage{}, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	return a.consumeResponses(ctx, resp, model, emit)
}

// consumeResponses drains an opened Responses stream.
func (a *OpenAIResponsesAdapter) consumeResponses(ctx context.Context, resp *http.Response, model string, emit func(text string) bool) (Usage, string, error) {

	var usage Usage
	var finalModel string
	completed := false
	var streamedText strings.Builder
	streamErr := readSSE(ctx, resp.Body, func(ev sseEvent) error {
		data := strings.TrimSpace(ev.Data)
		if data == "" || data == "[DONE]" {
			return nil
		}
		var raw struct {
			Type     string `json:"type"`
			Delta    string `json:"delta"`
			Response *struct {
				ID     string `json:"id"`
				Model  string `json:"model"`
				Status string `json:"status"`
				Usage  *struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
				IncompleteDetails *struct {
					Reason string `json:"reason"`
				} `json:"incomplete_details"`
				Output []struct {
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"output"`
			} `json:"response"`
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal([]byte(data), &raw); err != nil {
			return fmt.Errorf("providers: decode responses event: %w", err)
		}
		switch raw.Type {
		case "response.output_text.delta":
			streamedText.WriteString(raw.Delta)
			if raw.Delta != "" && !emit(raw.Delta) {
				return errStreamDone
			}
			return nil
		case "response.completed":
			completed = true
			if raw.Response != nil {
				finalModel = firstNonEmpty(raw.Response.Model, model)
				if raw.Response.Usage != nil {
					usage.InputTokens = raw.Response.Usage.InputTokens
					usage.OutputTokens = raw.Response.Usage.OutputTokens
				}
				if raw.Response.Error != nil && raw.Response.Error.Message != "" {
					return &ProviderError{
						Code:    ErrUpstreamError,
						Message: truncate(scrubString(raw.Response.Error.Message, a.APIKey), 300),
					}
				}
				// Fallback: emit final text when no deltas arrived
				// (some gateways only send the completed envelope).
				if streamedText.Len() == 0 {
					for _, item := range raw.Response.Output {
						for _, part := range item.Content {
							if part.Text != "" && !emit(part.Text) {
								return errStreamDone
							}
							streamedText.WriteString(part.Text)
						}
					}
				}
			}
			return errStreamDone
		case "response.failed":
			msg := "response failed"
			code := ErrUpstreamError
			if raw.Response != nil && raw.Response.Error != nil {
				if raw.Response.Error.Message != "" {
					msg = raw.Response.Error.Message
				}
				code = responsesErrorCode(raw.Response.Error.Code, raw.Response.Error.Message)
			}
			return &ProviderError{
				Code:    code,
				Message: truncate(scrubString(msg, a.APIKey), 300),
			}
		case "response.incomplete":
			reason := "response incomplete"
			if raw.Response != nil && raw.Response.IncompleteDetails != nil && raw.Response.IncompleteDetails.Reason != "" {
				reason = raw.Response.IncompleteDetails.Reason
			}
			return &ProviderError{
				Code:    ErrUpstreamError,
				Message: truncate(scrubString(reason, a.APIKey), 300),
			}
		case "error":
			msg := firstNonEmpty(raw.Message, "stream error")
			return &ProviderError{
				Code:    responsesErrorCode(raw.Code, msg),
				Message: truncate(scrubString(msg, a.APIKey), 300),
			}
		default:
			// response.created / in_progress / output_item.* etc.:
			// envelope events need no handling for text streaming.
			return nil
		}
	})
	if isStreamDone(streamErr) {
		streamErr = nil
	}
	if streamErr != nil {
		if ctx.Err() != nil {
			return Usage{}, "", transportError(ctx.Err(), a.APIKey)
		}
		if _, ok := streamErr.(*ProviderError); ok {
			return Usage{}, "", streamErr
		}
		return Usage{}, "", &ProviderError{
			Code:    ErrUpstreamError,
			Message: truncate(scrubString(streamErr.Error(), a.APIKey), 300),
			Err:     streamErr,
		}
	}
	if !completed {
		return Usage{}, "", &ProviderError{
			Code:    ErrUpstreamError,
			Message: "responses stream ended before response.completed",
		}
	}
	return usage, firstNonEmpty(finalModel, model), nil
}

// Chat streams response.output_text.delta events through completion.
// Initial HTTP failures are returned directly, like the other adapters.
func (a *OpenAIResponsesAdapter) Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	resp, model, err := a.openResponses(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make(chan StreamEvent, 16)
	go func() {
		defer close(out)
		defer func() { _ = resp.Body.Close() }()
		usage, _, err := a.consumeResponses(ctx, resp, model, func(text string) bool {
			return sendStreamEvent(ctx, out, StreamEvent{Text: text})
		})
		if err != nil {
			// Deliver the failure even if ctx is done, one attempt.
			select {
			case out <- StreamEvent{Err: err}:
			default:
			}
			return
		}
		sendStreamEvent(ctx, out, StreamEvent{Done: true, Usage: usage})
	}()
	return out, nil
}

// Complete aggregates the (mandatory) streaming call into one result.
func (a *OpenAIResponsesAdapter) Complete(ctx context.Context, req ChatRequest) (*Completion, error) {
	ctx, cancel := timedCtx(ctx, completeTimeout)
	defer cancel()
	var text strings.Builder
	usage, model, err := a.streamResponses(ctx, req, func(delta string) bool {
		text.WriteString(delta)
		return true
	})
	if err != nil {
		return nil, err
	}
	return &Completion{Text: text.String(), Model: model, Usage: usage}, nil
}

// ListModels reads the plan model catalog. Accepts both the platform
// shape ({data:[{id}]}) and the plan catalog shape
// ({models:[{slug, display_name, visibility}]}), filtering to
// visibility "list" where that field is present (VERIFY Dec 2026).
func (a *OpenAIResponsesAdapter) ListModels(ctx context.Context) ([]Model, error) {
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
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if err := decodeJSONBody(resp, &decoded, a.APIKey); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(decoded.Data)+len(decoded.Models))
	for _, entry := range decoded.Data {
		if entry.ID != "" {
			models = append(models, Model{ID: entry.ID, Name: entry.ID})
		}
	}
	for _, entry := range decoded.Models {
		if entry.Slug == "" {
			continue
		}
		if entry.Visibility != "" && entry.Visibility != "list" {
			continue
		}
		models = append(models, Model{
			ID:   entry.Slug,
			Name: firstNonEmpty(entry.DisplayName, entry.Slug),
		})
	}
	return models, nil
}

// responsesErrorCode maps Responses error codes onto our taxonomy.
func responsesErrorCode(code, message string) ErrorCode {
	lower := strings.ToLower(code + " " + message)
	switch {
	case strings.Contains(lower, "rate") || (strings.Contains(lower, "limit") && strings.Contains(lower, "usage")):
		return ErrRateLimited
	case strings.Contains(lower, "unauthorized") || strings.Contains(lower, "invalid token") ||
		strings.Contains(lower, "revoked") || strings.Contains(lower, "401"):
		return ErrAuthFailed
	case strings.Contains(lower, "billing") || strings.Contains(lower, "quota") || strings.Contains(lower, "credit"):
		return ErrNoCredits
	case strings.Contains(lower, "region") || strings.Contains(lower, "territory"):
		return ErrRegionBlocked
	case strings.Contains(lower, "unsupported") || strings.Contains(lower, "subscription_sharing"):
		return ErrUnsupportedRequest
	default:
		return ErrUpstreamError
	}
}
