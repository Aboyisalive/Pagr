// SPDX-License-Identifier: AGPL-3.0-only

// Package providers is Pagr's server-side AI provider layer (build plan
// Phase 3, AI integration plan sections 4-7). The rest of the app talks to
// the Provider interface and never knows which upstream answered.
//
// Two vocabularies meet here and must not be confused:
//
//   - ProviderKind is the wire adapter: openai_chat, openai_responses,
//     anthropic, plus the reserved on_device, local_endpoint and cli_bridge
//     kinds (declared, not implemented server-side in Phase 3A).
//   - ConnectionKind (stored in provider_connections.kind) is how the user
//     connected: openrouter, meta, chatgpt_plan, api_key, local_endpoint.
package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// ProviderKind identifies a wire adapter (AI plan section 4.1).
type ProviderKind string

const (
	KindOpenAIChat      ProviderKind = "openai_chat"
	KindOpenAIResponses ProviderKind = "openai_responses"
	KindAnthropic       ProviderKind = "anthropic"
	// Reserved kinds: declared per the plan, not implemented server-side.
	KindOnDevice      ProviderKind = "on_device"
	KindLocalEndpoint ProviderKind = "local_endpoint"
	KindCLIBridge     ProviderKind = "cli_bridge"
)

// Valid reports whether k is a known adapter kind (including reserved ones).
func (k ProviderKind) Valid() bool {
	switch k {
	case KindOpenAIChat, KindOpenAIResponses, KindAnthropic,
		KindOnDevice, KindLocalEndpoint, KindCLIBridge:
		return true
	}
	return false
}

// Implemented reports whether a server-side adapter exists for k.
func (k ProviderKind) Implemented() bool {
	switch k {
	case KindOpenAIChat, KindOpenAIResponses, KindAnthropic:
		return true
	}
	return false
}

// ConnectionKind is provider_connections.kind: how the user connected.
type ConnectionKind string

const (
	ConnectionOpenRouter  ConnectionKind = "openrouter"
	ConnectionMeta        ConnectionKind = "meta"
	ConnectionChatGPTPlan ConnectionKind = "chatgpt_plan"
	ConnectionAPIKey      ConnectionKind = "api_key"
	ConnectionLocal       ConnectionKind = "local_endpoint"
)

// ValidConnectionKind reports whether k is a known connection kind.
func ValidConnectionKind(k ConnectionKind) bool {
	switch k {
	case ConnectionOpenRouter, ConnectionMeta, ConnectionChatGPTPlan,
		ConnectionAPIKey, ConnectionLocal:
		return true
	}
	return false
}

// Capabilities describes what an adapter can do. Free means no marginal
// cost to the user (on-device, free-tier model, or a ChatGPT plan).
// MaxContext is the best-known context window in tokens; 0 means unknown.
type Capabilities struct {
	Streaming  bool
	JSONSchema bool // structured output via the adapter's native mechanism
	ModelList  bool
	Free       bool
	MaxContext int
}

// Message is one chat turn. Role is "user", "assistant" or "system".
type Message struct {
	Role    string
	Content string
}

// Role names used in Message.Role.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// ChatRequest is one completion request. Temperature is a pointer so
// "unset" (adapter default) is distinguishable from an explicit 0.
// JSONSchema, when non-nil, is a raw JSON Schema document; adapters that
// cannot honour it must fail with an unsupported_request error rather
// than silently ignoring it. MaxTokens 0 means the adapter default.
type ChatRequest struct {
	Model       string
	System      string
	Messages    []Message
	MaxTokens   int
	Temperature *float32
	JSONSchema  json.RawMessage
}

// Usage reports token counts for a completed call; fields are 0 when the
// upstream did not report them.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// StreamEvent is one item on a Chat stream. Exactly one of these holds on
// the final event: Done (optionally with Usage) on success, or Err on
// failure. Text carries incremental assistant text on non-final events.
// Mid-stream failures are delivered as a final Err event (the channel is
// then closed); failures before streaming starts are returned directly
// from Chat as an error.
type StreamEvent struct {
	Text  string
	Done  bool
	Err   error
	Usage Usage
}

// Completion is a non-streaming result (generation, summaries).
type Completion struct {
	Text  string
	Model string
	Usage Usage
}

// Model is one entry from ListModels.
type Model struct {
	ID            string
	Name          string // display name; falls back to ID when empty
	Free          bool   // no marginal cost (free tier / plan / zero pricing)
	ContextLength int    // tokens; 0 when unknown
}

// Provider is the server-side contract every adapter implements.
type Provider interface {
	Kind() ProviderKind
	Capabilities() Capabilities
	Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
	Complete(ctx context.Context, req ChatRequest) (*Completion, error)
	ListModels(ctx context.Context) ([]Model, error)
}

// Config builds an adapter. APIKey is a secret: it must never be logged
// or included in errors (adapters scrub upstream bodies with it).
// Headers are extra request headers (for example OpenRouter attribution).
// HTTPClient, when nil, is built by NewProvider with the SSRF guard's
// safe transport; tests inject a client pointed at a fixture server.
type Config struct {
	Kind         ProviderKind
	BaseURL      string
	APIKey       string
	DefaultModel string
	Headers      map[string]string
	HTTPClient   *http.Client
}

// Preset base URLs (AI plan sections 5.3-5.5; VERIFY-checked Dec 2026).
const (
	OpenAIBaseURL     = "https://api.openai.com/v1"
	OpenRouterBaseURL = "https://openrouter.ai/api/v1"
	MetaBaseURL       = "https://api.meta.ai/v1"
	AnthropicBaseURL  = "https://api.anthropic.com/v1"
	NvidiaBaseURL     = "https://integrate.api.nvidia.com/v1"
	// DeepSeekBaseURL is DeepSeek's OpenAI-compatible endpoint;
	// the adapter appends /models and /chat/completions to it
	// (no /v1 suffix in DeepSeek's documented base URL).
	DeepSeekBaseURL = "https://api.deepseek.com"
	// GoogleBaseURL is Gemini's OpenAI-compatible endpoint; the
	// adapter appends /models and /chat/completions to it.
	GoogleBaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"
	// GroqBaseURL is Groq's OpenAI-compatible endpoint. Groq also
	// serves Whisper transcription models, so a Groq key is a
	// dictation-capable connection.
	GroqBaseURL = "https://api.groq.com/openai/v1"
)

// ProviderPreset is one entry in the API-key provider dropdown. The
// client sends only the preset id; kind, adapter and base URL are
// chosen here, server-side, so a preset can never be pointed at a
// client-supplied host (the SSRF guard still validates the pinned
// dial and every redirect). Adding a provider later is one entry
// here plus one dropdown entry in the web client. The custom preset
// is the escape hatch: the client supplies adapter + base URL and
// the existing SSRF rules apply unchanged.
type ProviderPreset struct {
	ID      string
	Label   string
	Kind    ConnectionKind
	Adapter ProviderKind
	BaseURL string // empty for custom (client-supplied, SSRF-checked)
}

var providerPresets = []ProviderPreset{
	{ID: "nvidia", Label: "NVIDIA", Kind: ConnectionAPIKey, Adapter: KindOpenAIChat, BaseURL: NvidiaBaseURL},
	{ID: "google", Label: "Google", Kind: ConnectionAPIKey, Adapter: KindOpenAIChat, BaseURL: GoogleBaseURL},
	{ID: "meta", Label: "Meta", Kind: ConnectionMeta, Adapter: KindOpenAIChat, BaseURL: MetaBaseURL},
	{ID: "openai", Label: "OpenAI", Kind: ConnectionAPIKey, Adapter: KindOpenAIChat, BaseURL: OpenAIBaseURL},
	{ID: "openrouter", Label: "OpenRouter", Kind: ConnectionOpenRouter, Adapter: KindOpenAIChat, BaseURL: OpenRouterBaseURL},
	// Anthropic uses the native Messages adapter (x-api-key +
	// anthropic-version headers, /v1/messages, /v1/models), not
	// the OpenAI-compatible surface.
	{ID: "anthropic", Label: "Anthropic", Kind: ConnectionAPIKey, Adapter: KindAnthropic, BaseURL: AnthropicBaseURL},
	{ID: "deepseek", Label: "DeepSeek", Kind: ConnectionAPIKey, Adapter: KindOpenAIChat, BaseURL: DeepSeekBaseURL},
	{ID: "groq", Label: "Groq", Kind: ConnectionAPIKey, Adapter: KindOpenAIChat, BaseURL: GroqBaseURL},
	{ID: "custom", Label: "Custom", Kind: ConnectionAPIKey, Adapter: KindOpenAIChat},
}

// LookupProviderPreset resolves a dropdown preset id.
func LookupProviderPreset(id string) (ProviderPreset, bool) {
	for _, preset := range providerPresets {
		if preset.ID == id {
			return preset, true
		}
	}
	return ProviderPreset{}, false
}

// ProviderPresets returns the supported API-key providers, in
// dropdown order.
func ProviderPresets() []ProviderPreset {
	out := make([]ProviderPreset, len(providerPresets))
	copy(out, providerPresets)
	return out
}

// MetaDefaultModel is the current recommended Muse Spark model id.
// It is only a fallback: callers must fetch the live list (ListModels)
// and store the chosen id per connection (AI plan section 5.4.1).
const MetaDefaultModel = "muse-spark-1.3"

// MetaPreset returns the openai_chat Config for a Meta Model API key.
func MetaPreset(apiKey string) Config {
	return Config{
		Kind:         KindOpenAIChat,
		BaseURL:      MetaBaseURL,
		APIKey:       apiKey,
		DefaultModel: MetaDefaultModel,
	}
}

// OpenRouterPreset returns the openai_chat Config for an OpenRouter key,
// including the X-Title attribution header OpenRouter asks clients to
// send. (HTTP-Referer is intentionally left to deployments that know
// their public origin.)
func OpenRouterPreset(apiKey string) Config {
	return Config{
		Kind:    KindOpenAIChat,
		BaseURL: OpenRouterBaseURL,
		APIKey:  apiKey,
		Headers: map[string]string{
			"X-Title": "Pagr",
		},
	}
}

// AnthropicPreset returns the anthropic Config for a personal API key.
func AnthropicPreset(apiKey string) Config {
	return Config{
		Kind:    KindAnthropic,
		BaseURL: AnthropicBaseURL,
		APIKey:  apiKey,
	}
}

// DeepSeekPreset returns the openai_chat Config for a DeepSeek key.
func DeepSeekPreset(apiKey string) Config {
	return Config{
		Kind:    KindOpenAIChat,
		BaseURL: DeepSeekBaseURL,
		APIKey:  apiKey,
	}
}

// OpenAIPreset returns the openai_chat Config for a personal OpenAI key.
func OpenAIPreset(apiKey string) Config {
	return Config{
		Kind:    KindOpenAIChat,
		BaseURL: OpenAIBaseURL,
		APIKey:  apiKey,
	}
}

// NewProvider builds the adapter for cfg.Kind. Reserved kinds return an
// unsupported_request ProviderError (they are browser/desktop concerns).
func NewProvider(cfg Config) (Provider, error) {
	return NewProviderWithGuard(cfg, DefaultSSRFGuard())
}

// NewProviderWithGuard builds an adapter whose HTTP client enforces the
// SSRF guard at dial and redirect time, unless cfg.HTTPClient is set
// (tests). cfg.APIKey is never logged.
func NewProviderWithGuard(cfg Config, guard *SSRFGuard) (Provider, error) {
	if !cfg.Kind.Valid() {
		return nil, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: fmt.Sprintf("unknown provider kind %q", cfg.Kind),
		}
	}
	if !cfg.Kind.Implemented() {
		return nil, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: fmt.Sprintf("provider kind %q is reserved and not implemented on the server", cfg.Kind),
		}
	}
	client := cfg.HTTPClient
	if client == nil {
		client = SafeHTTPClient(guard)
	}
	base := strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")
	switch cfg.Kind {
	case KindOpenAIChat:
		return &OpenAIChatAdapter{
			BaseURL:      base,
			APIKey:       cfg.APIKey,
			DefaultModel: cfg.DefaultModel,
			Headers:      cfg.Headers,
			HTTPClient:   client,
		}, nil
	case KindOpenAIResponses:
		return &OpenAIResponsesAdapter{
			BaseURL:      base,
			APIKey:       cfg.APIKey,
			DefaultModel: cfg.DefaultModel,
			Headers:      cfg.Headers,
			HTTPClient:   client,
		}, nil
	case KindAnthropic:
		return &AnthropicAdapter{
			BaseURL:      base,
			APIKey:       cfg.APIKey,
			DefaultModel: cfg.DefaultModel,
			Headers:      cfg.Headers,
			HTTPClient:   client,
		}, nil
	}
	return nil, &ProviderError{
		Code:    ErrUnsupportedRequest,
		Message: fmt.Sprintf("provider kind %q is not implemented", cfg.Kind),
	}
}

// resolveModel picks req.Model, then the adapter default.
func resolveModel(reqModel, def string) string {
	if strings.TrimSpace(reqModel) != "" {
		return reqModel
	}
	return def
}

// noModelError is returned when neither the request nor the adapter names
// a model.
func noModelError() error {
	return &ProviderError{
		Code:    ErrModelUnavailable,
		Message: "no model configured for this connection",
	}
}
