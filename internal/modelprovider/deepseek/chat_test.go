package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"ontofly/internal/agentrun/dto"
	"ontofly/internal/modelprovider"
)

func TestDeepSeekAdapterStreamsTextDeltas(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if !request.Stream || r.Header.Get("Accept") != "text/event-stream" {
			t.Fatalf("stream request = %#v, accept = %q", request, r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, data := range []string{
			`{"choices":[{"delta":{"role":"assistant","content":"你"}}]}`,
			`{"choices":[{"delta":{"content":"好"}}]}`,
			`{"choices":[{"delta":{"content":"！"},"finish_reason":"stop"}]}`,
		} {
			_, _ = w.Write([]byte("data: " + data + "\n\n"))
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	deltas := []string{}
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:      dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages:    []dto.Message{{Role: "user", Content: "hello"}},
		OnTextDelta: func(delta string) { deltas = append(deltas, delta) },
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if response.Text != "你好！" {
		t.Fatalf("response text = %q, want 你好！", response.Text)
	}
	if !reflect.DeepEqual(deltas, []string{"你", "好", "！"}) {
		t.Fatalf("deltas = %#v", deltas)
	}
}

func TestDeepSeekAdapterStreamsThinkDeltas(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, data := range []string{
			`{"choices":[{"delta":{"role":"assistant","reasoning_content":"let me "}}]}`,
			`{"choices":[{"delta":{"reasoning_content":"think"}}]}`,
			`{"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}]}`,
		} {
			_, _ = w.Write([]byte("data: " + data + "\n\n"))
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	thinkDeltas := []string{}
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:       dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages:     []dto.Message{{Role: "user", Content: "hi"}},
		OnThinkDelta: func(delta string) { thinkDeltas = append(thinkDeltas, delta) },
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if response.Text != "answer" || response.Think != "let me think" {
		t.Fatalf("response = %#v, want text=answer think='let me think'", response)
	}
	if !reflect.DeepEqual(thinkDeltas, []string{"let me ", "think"}) {
		t.Fatalf("think deltas = %#v", thinkDeltas)
	}
}

func TestDeepSeekAdapterCapturesReasoningAndFinishReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for _, data := range []string{
			`{"choices":[{"delta":{"role":"assistant","reasoning_content":"let me think"}}]}`,
			`{"choices":[{"delta":{"content":"answer"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		} {
			_, _ = w.Write([]byte("data: " + data + "\n\n"))
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if response.Text != "answer" {
		t.Fatalf("text = %q, want answer", response.Text)
	}
	if response.Think != "let me think" {
		t.Fatalf("think = %q, want 'let me think'", response.Think)
	}
	if response.FinishReason != "stop" {
		t.Fatalf("finish_reason = %q, want stop", response.FinishReason)
	}
}

func TestDeepSeekAdapterAssemblesStreamedToolCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " +
			`{"choices":[{"delta":{"reasoning_content":"inspect ontology first"}}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: " +
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"current_","arguments":"{\"zone\":"}}]}}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: " +
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"time","arguments":"\"UTC\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "time"}},
		Tools: []dto.ToolDefinition{{
			Name: "current_time", Parameters: map[string]any{"type": "object"},
		}},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if len(response.ToolCalls) != 1 || response.ToolCalls[0].Name != "current_time" || response.ToolCalls[0].ID != "call-1" {
		t.Fatalf("tool calls = %#v", response.ToolCalls)
	}
	if response.ToolCalls[0].Arguments["zone"] != "UTC" {
		t.Fatalf("tool arguments = %#v", response.ToolCalls[0].Arguments)
	}
	if response.Think != "inspect ontology first" || response.FinishReason != "tool_calls" {
		t.Fatalf("tool-call metadata = %#v", response)
	}
}

func TestDeepSeekV4AdapterReturnsReasoningContentOnToolRoundTrip(t *testing.T) {
	requestCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		var request openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		if requestCount == 1 {
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","reasoning_content":"I need the ontology","tool_calls":[{"id":"call-1","type":"function","function":{"name":"inspect_ontology","arguments":"{\"question\":\"revenue\"}"}}]}}]}`))
			return
		}
		if len(request.Messages) != 3 {
			t.Fatalf("second request messages = %#v", request.Messages)
		}
		assistant := request.Messages[1]
		if assistant.Role != "assistant" || assistant.ReasoningContent != "I need the ontology" || len(assistant.ToolCalls) != 1 {
			t.Fatalf("assistant round trip = %#v", assistant)
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	first, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-flash"},
		Messages: []dto.Message{{Role: "user", Content: "revenue"}},
		Tools:    []dto.ToolDefinition{{Name: "inspect_ontology", Parameters: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatalf("first Invoke returned error: %v", err)
	}
	if first.Think != "I need the ontology" || len(first.ToolCalls) != 1 {
		t.Fatalf("first response = %#v", first)
	}

	second, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config: dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-flash"},
		Messages: []dto.Message{
			{Role: "user", Content: "revenue"},
			{Role: "assistant", ReasoningContent: first.Think, ToolCallID: "call-1", ToolName: "inspect_ontology", ToolArguments: first.ToolCalls[0].Arguments},
			{Role: "tool", Content: "ontology terms", ToolCallID: "call-1", ToolName: "inspect_ontology"},
		},
		Tools: []dto.ToolDefinition{{Name: "inspect_ontology", Parameters: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatalf("second Invoke returned error: %v", err)
	}
	if second.Text != "done" {
		t.Fatalf("second response = %#v", second)
	}
}

func TestDeepSeekAdapterReturnsMidStreamProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"partial"}}]}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"error":{"message":"quota exceeded"}}` + "\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "hello"}},
	})
	if err == nil || err.Error() != "deepseek stream failed: quota exceeded" {
		t.Fatalf("Invoke error = %v", err)
	}
}

func TestDeepSeekAdapterRejectsTruncatedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"partial"}}]}` + "\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "hello"}},
	})
	if err == nil || err.Error() != "deepseek stream terminated before completion" {
		t.Fatalf("Invoke error = %v", err)
	}
}

func TestDeepSeekAdapterRejectsTokenLimitFinish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"partial"},"finish_reason":"length"}]}` + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "hello"}},
	})
	if err == nil || err.Error() != "deepseek stream stopped because the token limit was reached" {
		t.Fatalf("Invoke error = %v", err)
	}
}

func TestDeepSeekAdapterRejectsTokenLimitInJSONFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"partial"},"finish_reason":"length"}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "hello"}},
	})
	if err == nil || err.Error() != "deepseek response stopped because the token limit was reached" {
		t.Fatalf("Invoke error = %v", err)
	}
}

func newTestAdapter(t *testing.T, server *httptest.Server) *Adapter {
	t.Helper()
	t.Setenv("TEST_DEEPSEEK_API_KEY", "test-key")
	adapter, err := New(testManifest(server.URL), server.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	return adapter
}

func testManifest(baseURL string) modelprovider.Manifest {
	min, max := 0.0, 2.0
	return modelprovider.Manifest{
		ID: "deepseek", Label: "DeepSeek", Adapter: "chat_completions", DefaultModel: "deepseek-v4-flash",
		Endpoint: modelprovider.EndpointConfig{DefaultBaseURL: baseURL, APIKeyEnv: "TEST_DEEPSEEK_API_KEY", BaseURLEnv: "TEST_DEEPSEEK_BASE_URL", DefaultModelEnv: "TEST_DEEPSEEK_MODEL"},
		EnvFallbacks: []modelprovider.EnvFallback{{
			When: map[string]string{"LLM_PROVIDER": "deepseek"}, APIKeyEnv: "LLM_API_KEY", BaseURLEnv: "LLM_BASE_URL", DefaultModelEnv: "LLM_MODEL",
		}},
		Discovery: modelprovider.DiscoveryRules{IncludePatterns: []string{"(?i)deepseek"}},
		Models: []modelprovider.ModelCard{
			{ID: "deepseek-v4-flash", Parameters: map[string]modelprovider.ParameterRule{"temperature": {Supported: true, Type: "number", Min: &min, Max: &max}}},
			{ID: "deepseek-chat", Capabilities: map[string]bool{"structured_output": true}},
			{ID: "deepseek-reasoner"},
		},
	}
}

func TestDeepSeekAdapterInvokesChatCompletionsAndParsesToolCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("path = %q, want /chat/completions", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("authorization header was not set")
		}
		var request openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request.Model != "deepseek-chat" || len(request.Tools) != 1 {
			t.Fatalf("request = %#v, want model and one tool", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call-1","type":"function","function":{"name":"current_time","arguments":"{}"}}]}}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Input:    "what time is it?",
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat", SystemPrompt: "be concise", Temperature: 0.5},
		Messages: []dto.Message{{Role: "user", Content: "what time is it?"}},
		Tools:    []dto.ToolDefinition{{Name: "current_time", Parameters: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if len(response.ToolCalls) != 1 || response.ToolCalls[0].Name != "current_time" {
		t.Fatalf("tool calls = %#v", response.ToolCalls)
	}
}

func TestDeepSeekAdapterSendsResponseFormatForStructuredOutputModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request.ResponseFormat == nil || request.ResponseFormat.Type != "json_object" {
			t.Fatalf("response_format = %#v, want json_object", request.ResponseFormat)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"{\"symbol\":\"00700.HK\"}"}}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
		Messages: []dto.Message{{Role: "user", Content: "extract"}},
		ResponseFormat: &dto.ResponseFormat{
			Type:       "json_schema",
			JSONSchema: &dto.JSONSchemaFormatSpec{Name: "extract", Strict: true, Schema: map[string]any{"type": "object"}},
		},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
}

func TestDeepSeekAdapterSkipsResponseFormatWithoutCapability(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request.ResponseFormat != nil {
			t.Fatalf("response_format = %#v, want nil", request.ResponseFormat)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"{\"symbol\":\"00700.HK\"}"}}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-reasoner"},
		Messages: []dto.Message{{Role: "user", Content: "extract"}},
		ResponseFormat: &dto.ResponseFormat{
			Type:       "json_schema",
			JSONSchema: &dto.JSONSchemaFormatSpec{Name: "extract", Strict: true, Schema: map[string]any{"type": "object"}},
		},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
}

func TestDeepSeekAdapterListsModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Fatalf("path = %q, want /models", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-reasoner"},{"id":"deepseek-chat"}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels returned error: %v", err)
	}
	if len(models) != 2 || models[0] != "deepseek-chat" || models[1] != "deepseek-reasoner" {
		t.Fatalf("models = %#v", models)
	}
}

func TestDeepSeekV4AdapterUsesStructuredThinkingOptions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if request.Thinking == nil || request.Thinking.Type != "enabled" || request.ReasoningEffort != "high" {
			t.Errorf("thinking settings = %#v, effort = %q", request.Thinking, request.ReasoningEffort)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config:   dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-flash"},
		Messages: []dto.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
}

func TestDeepSeekAdapterDoesNotMockWhenUnconfigured(t *testing.T) {
	t.Setenv("TEST_DEEPSEEK_API_KEY", "")
	adapter, newErr := New(testManifest("https://api.deepseek.com"), http.DefaultClient)
	if newErr != nil {
		t.Fatalf("New returned error: %v", newErr)
	}
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{})
	if err == nil {
		t.Fatal("Invoke should fail when DeepSeek credentials are absent")
	}
}

func TestDeepSeekAdapterUsesOntoBizLLMEnvironment(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("DEEPSEEK_BASE_URL", "")
	t.Setenv("DEEPSEEK_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("LLM_PROVIDER", "deepseek")
	t.Setenv("LLM_API_KEY", "ontobiz-key")
	t.Setenv("LLM_BASE_URL", "https://deepseek.example/v1/")
	t.Setenv("LLM_MODEL", "deepseek-v4-flash")
	t.Setenv("TEST_DEEPSEEK_API_KEY", "")
	t.Setenv("TEST_DEEPSEEK_BASE_URL", "")
	t.Setenv("TEST_DEEPSEEK_MODEL", "")

	adapter, err := New(testManifest("https://api.deepseek.com"), nil)
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	if adapter.APIKey() != "ontobiz-key" || adapter.BaseURL() != "https://deepseek.example/v1" {
		t.Fatalf("adapter environment mapping did not use OntoBiz aliases")
	}
	if adapter.DefaultModel() != "deepseek-v4-flash" {
		t.Fatalf("default model = %q", adapter.DefaultModel())
	}
}

func TestIdleWatchdogReaderExpiresSilentStream(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	watchdog := newIdleWatchdogReader(reader, 100*time.Millisecond)
	defer watchdog.Stop()

	started := time.Now()
	_, err := watchdog.Read(make([]byte, 16))
	if !errors.Is(err, errStreamIdleTimeout) {
		t.Fatalf("Read error = %v, want errStreamIdleTimeout", err)
	}
	if elapsed := time.Since(started); elapsed < 100*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("watchdog fired after %s, want close to 100ms", elapsed)
	}
}

func TestIdleWatchdogReaderSurvivesActiveStream(t *testing.T) {
	reader, writer := io.Pipe()
	watchdog := newIdleWatchdogReader(reader, 200*time.Millisecond)
	defer watchdog.Stop()
	defer func() { _ = writer.Close() }()

	go func() {
		for i := 0; i < 10; i++ {
			if _, err := writer.Write([]byte("x")); err != nil {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	}()

	buffer := make([]byte, 1)
	for i := 0; i < 10; i++ {
		if _, err := watchdog.Read(buffer); err != nil {
			t.Fatalf("Read %d returned error: %v", i, err)
		}
	}
	watchdog.mu.Lock()
	expired := watchdog.expired
	watchdog.mu.Unlock()
	if expired {
		t.Fatal("watchdog expired on an active stream")
	}
}

func TestDecodeOpenAIChatStreamReportsIdleTimeout(t *testing.T) {
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	watchdog := newIdleWatchdogReader(reader, 80*time.Millisecond)
	defer watchdog.Stop()

	_, err := decodeOpenAIChatStream(watchdog, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "stream considered dead") {
		t.Fatalf("decode error = %v, want idle-timeout message", err)
	}
}
