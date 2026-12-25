// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Shared provider contract suite (AI plan section 11): every adapter
// runs the same streaming / completion / model-list / error-mapping
// expectations against recorded-HTTP fixtures (testdata/).

const fixtureText = "Hello from fixtures"

type fixtureServer struct {
	server  *httptest.Server
	mu      sync.Mutex
	headers []http.Header
	bodies  []string
}

func (f *fixtureServer) record(r *http.Request, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.headers = append(f.headers, r.Header.Clone())
	f.bodies = append(f.bodies, string(body))
}

func (f *fixtureServer) lastHeaders() http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.headers) == 0 {
		return nil
	}
	return f.headers[len(f.headers)-1]
}

func (f *fixtureServer) lastBody() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) == 0 {
		return ""
	}
	return f.bodies[len(f.bodies)-1]
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err, "fixture %s", name)
	return raw
}

func newFixtureServer(t *testing.T, modelsFixture string) *fixtureServer {
	t.Helper()
	// Pre-read fixtures on the test goroutine (handlers run elsewhere
	// and must not call require/FailNow).
	fixtures := map[string][]byte{
		"openai_chat_stream.sse":    readFixture(t, "openai_chat_stream.sse"),
		"openai_chat_complete.json": readFixture(t, "openai_chat_complete.json"),
		"openai_responses.sse":      readFixture(t, "openai_responses_stream.sse"),
		"anthropic_stream.sse":      readFixture(t, "anthropic_stream.sse"),
		"anthropic_complete.json":   readFixture(t, "anthropic_complete.json"),
		"models":                    readFixture(t, modelsFixture),
	}
	fs := &fixtureServer{}
	serve := func(w http.ResponseWriter, r *http.Request, body []byte, contentType string) {
		raw, _ := io.ReadAll(r.Body)
		fs.record(r, raw)
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fs.record(r, raw)
		if strings.Contains(string(raw), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write(fixtures["openai_chat_stream.sse"])
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixtures["openai_chat_complete.json"])
	})
	mux.HandleFunc("/responses", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, fixtures["openai_responses.sse"], "text/event-stream")
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		fs.record(r, raw)
		if strings.Contains(string(raw), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write(fixtures["anthropic_stream.sse"])
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixtures["anthropic_complete.json"])
	})
	mux.HandleFunc("/models", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, fixtures["models"], "application/json")
	})
	fs.server = httptest.NewServer(mux)
	t.Cleanup(fs.server.Close)
	return fs
}

func drainChat(t *testing.T, ch <-chan StreamEvent) (string, Usage) {
	t.Helper()
	var text strings.Builder
	var usage Usage
	sawDone := false
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				require.True(t, sawDone, "stream must end with a Done event")
				return text.String(), usage
			}
			require.NoError(t, ev.Err)
			text.WriteString(ev.Text)
			if ev.Done {
				sawDone = true
				usage = ev.Usage
			}
		case <-timeout:
			t.Fatal("timed out draining chat stream")
			return "", Usage{}
		}
	}
}

func runContractSuite(
	t *testing.T,
	newProvider func(baseURL string, client *http.Client) Provider,
	modelsFixture string,
	checkAuth func(t *testing.T, h http.Header),
) {
	t.Helper()
	fs := newFixtureServer(t, modelsFixture)
	provider := newProvider(fs.server.URL, fs.server.Client())
	ctx := context.Background()
	req := ChatRequest{
		Model:  "test-model",
		System: "You are a test assistant.",
		Messages: []Message{
			{Role: RoleUser, Content: "Say the fixture text"},
		},
	}

	t.Run("capabilities", func(t *testing.T) {
		caps := provider.Capabilities()
		assert.True(t, caps.Streaming)
		assert.True(t, caps.ModelList)
	})

	t.Run("chat streams fixture text with usage", func(t *testing.T) {
		ch, err := provider.Chat(ctx, req)
		require.NoError(t, err)
		text, usage := drainChat(t, ch)
		assert.Equal(t, fixtureText, text)
		assert.Equal(t, 11, usage.InputTokens)
		assert.Equal(t, 4, usage.OutputTokens)
		checkAuth(t, fs.lastHeaders())
	})

	t.Run("complete returns fixture text with usage", func(t *testing.T) {
		completion, err := provider.Complete(ctx, req)
		require.NoError(t, err)
		assert.Equal(t, fixtureText, completion.Text)
		assert.Equal(t, 11, completion.Usage.InputTokens)
		assert.Equal(t, 4, completion.Usage.OutputTokens)
		assert.Equal(t, "test-model", completion.Model)
	})

	t.Run("list models", func(t *testing.T) {
		models, err := provider.ListModels(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, models)
		found := false
		for _, m := range models {
			if m.ID == "test-model" {
				found = true
			}
		}
		assert.True(t, found, "models: %v", models)
	})

	t.Run("cancelled context fails", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := provider.Complete(cancelled, req)
		assert.Error(t, err)
	})

	t.Run("error mapping", func(t *testing.T) {
		cases := []struct {
			name       string
			status     int
			body       string
			retryAfter string
			want       ErrorCode
		}{
			{"401 auth", 401, `{"error":{"message":"bad key"}}`, "", ErrAuthFailed},
			{"402 credits", 402, `{"error":{"message":"no credits"}}`, "", ErrNoCredits},
			{"403 region", 403, `{"error":{"message":"not available in your region"}}`, "", ErrRegionBlocked},
			{"403 plain", 403, `{"error":{"message":"forbidden"}}`, "", ErrAuthFailed},
			{"404 model", 404, `{"error":{"message":"model not found"}}`, "", ErrModelUnavailable},
			{"429 limited", 429, `{"error":{"message":"slow down"}}`, "7", ErrRateLimited},
			{"500 upstream", 500, `{"error":{"message":"boom"}}`, "", ErrUpstreamError},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if tc.retryAfter != "" {
						w.Header().Set("Retry-After", tc.retryAfter)
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer errServer.Close()
				errProvider := newProvider(errServer.URL, errServer.Client())
				_, err := errProvider.Complete(ctx, req)
				require.Error(t, err)
				assert.Equal(t, tc.want, CodeOf(err), "err: %v", err)
				if tc.want == ErrRateLimited {
					var pe *ProviderError
					require.True(t, errors.As(err, &pe))
					assert.Equal(t, 7*time.Second, pe.RetryAfter)
				}
			})
		}
	})
}

func bearerAuth(t *testing.T, h http.Header) {
	t.Helper()
	require.NotNil(t, h)
	assert.Equal(t, "Bearer test-key", h.Get("Authorization"))
}

func anthropicAuth(t *testing.T, h http.Header) {
	t.Helper()
	require.NotNil(t, h)
	assert.Equal(t, "test-key", h.Get("x-api-key"))
	assert.Equal(t, AnthropicVersion, h.Get("anthropic-version"))
}

func TestContractOpenAIChat(t *testing.T) {
	runContractSuite(t, func(baseURL string, client *http.Client) Provider {
		return &OpenAIChatAdapter{BaseURL: baseURL, APIKey: "test-key", DefaultModel: "test-model", HTTPClient: client}
	}, "openai_chat_models.json", bearerAuth)
}

func TestContractOpenAIResponses(t *testing.T) {
	runContractSuite(t, func(baseURL string, client *http.Client) Provider {
		return &OpenAIResponsesAdapter{BaseURL: baseURL, APIKey: "test-key", DefaultModel: "test-model", HTTPClient: client}
	}, "openai_responses_models.json", bearerAuth)
}

func TestContractAnthropic(t *testing.T) {
	runContractSuite(t, func(baseURL string, client *http.Client) Provider {
		return &AnthropicAdapter{BaseURL: baseURL, APIKey: "test-key", DefaultModel: "test-model", HTTPClient: client}
	}, "anthropic_models.json", anthropicAuth)
}

func TestContractMockProvider(t *testing.T) {
	provider := &MockProvider{ModelID: "mock-1"}
	ctx := context.Background()
	req := ChatRequest{Messages: []Message{{Role: RoleUser, Content: "ping"}}}
	ch, err := provider.Chat(ctx, req)
	require.NoError(t, err)
	text, usage := drainChat(t, ch)
	assert.Equal(t, "mock reply: ping", text)
	assert.Equal(t, 3, usage.OutputTokens)

	completion, err := provider.Complete(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, "mock reply: ping", completion.Text)

	models, err := provider.ListModels(ctx)
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.Equal(t, "mock-1", models[0].ID)
	assert.True(t, models[0].Free)
}

func TestOpenAIChatFreeModelFlags(t *testing.T) {
	fs := newFixtureServer(t, "openai_chat_models.json")
	provider := &OpenAIChatAdapter{BaseURL: fs.server.URL, APIKey: "test-key", HTTPClient: fs.server.Client()}
	models, err := provider.ListModels(context.Background())
	require.NoError(t, err)
	byID := map[string]Model{}
	for _, m := range models {
		byID[m.ID] = m
	}
	assert.False(t, byID["test-model"].Free)
	assert.True(t, byID["vendor/free-model:free"].Free)
	assert.True(t, byID["openrouter/free"].Free)
}

func TestOpenAIResponsesStripsPreviewFields(t *testing.T) {
	fs := newFixtureServer(t, "openai_responses_models.json")
	provider := &OpenAIResponsesAdapter{BaseURL: fs.server.URL, APIKey: "test-key", HTTPClient: fs.server.Client()}
	temp := float32(0.7)
	_, err := provider.Complete(context.Background(), ChatRequest{
		Model:       "test-model",
		System:      "Be terse.",
		MaxTokens:   99,
		Temperature: &temp,
		Messages: []Message{
			{Role: RoleSystem, Content: "Extra system."},
			{Role: RoleUser, Content: "Hi"},
		},
	})
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(fs.lastBody()), &body))
	assert.Equal(t, false, body["store"])
	assert.Equal(t, true, body["stream"])
	_, hasTemp := body["temperature"]
	assert.False(t, hasTemp, "temperature must be stripped: %s", fs.lastBody())
	_, hasMax := body["max_output_tokens"]
	assert.False(t, hasMax)
	_, hasMaxTokens := body["max_tokens"]
	assert.False(t, hasMaxTokens)
	instructions, _ := body["instructions"].(string)
	assert.Contains(t, instructions, "Be terse.")
	assert.Contains(t, instructions, "Extra system.")
	assert.NotContains(t, fs.lastBody(), `"role":"system"`)
}

func TestOpenAIResponsesIncompleteStreamFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"))
	}))
	defer server.Close()
	provider := &OpenAIResponsesAdapter{BaseURL: server.URL, APIKey: "test-key", HTTPClient: server.Client()}
	_, err := provider.Complete(context.Background(), ChatRequest{
		Model:    "test-model",
		Messages: []Message{{Role: RoleUser, Content: "Hi"}},
	})
	require.Error(t, err)
	assert.Equal(t, ErrUpstreamError, CodeOf(err))
}

func TestAnthropicRejectsJSONSchema(t *testing.T) {
	provider := &AnthropicAdapter{BaseURL: "https://example.invalid/v1", APIKey: "test-key"}
	_, err := provider.Complete(context.Background(), ChatRequest{
		Model:      "test-model",
		JSONSchema: json.RawMessage(`{"type":"object"}`),
		Messages:   []Message{{Role: RoleUser, Content: "Hi"}},
	})
	require.Error(t, err)
	assert.Equal(t, ErrUnsupportedRequest, CodeOf(err))
	assert.False(t, provider.Capabilities().JSONSchema)
}

func TestReservedKindsNotImplemented(t *testing.T) {
	for _, kind := range []ProviderKind{KindOnDevice, KindLocalEndpoint, KindCLIBridge} {
		assert.True(t, kind.Valid(), kind)
		assert.False(t, kind.Implemented(), kind)
		_, err := NewProvider(Config{Kind: kind, BaseURL: "https://example.com", APIKey: "k"})
		require.Error(t, err, kind)
		assert.Equal(t, ErrUnsupportedRequest, CodeOf(err), kind)
	}
}

func TestMetaPreset(t *testing.T) {
	cfg := MetaPreset("meta-key")
	assert.Equal(t, KindOpenAIChat, cfg.Kind)
	assert.Equal(t, "https://api.meta.ai/v1", cfg.BaseURL)
	assert.NotEmpty(t, cfg.DefaultModel)
}

func TestMapHTTPErrorRetryAfterDate(t *testing.T) {
	when := time.Now().Add(42 * time.Second).UTC().Format(http.TimeFormat)
	pe := MapHTTPError(429, when, `{"error":{"message":"slow"}}`)
	assert.Equal(t, ErrRateLimited, pe.Code)
	assert.Greater(t, pe.RetryAfter, 30*time.Second)
	assert.LessOrEqual(t, pe.RetryAfter, 42*time.Second)
}
