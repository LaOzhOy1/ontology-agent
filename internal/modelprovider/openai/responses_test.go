package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/agentrun/dto"
	"ontofly/internal/modelprovider"
)

func newTestAdapter(t *testing.T, server *httptest.Server) *Adapter {
	t.Helper()
	t.Setenv("TEST_OPENAI_API_KEY", "test-key")
	adapter, err := New(testManifest(server.URL), server.Client())
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	return adapter
}

func testManifest(baseURL string) modelprovider.Manifest {
	min, max, step, defaultValue := 0.0, 2.0, 0.1, 0.3
	return modelprovider.Manifest{
		ID: "openai", Label: "OpenAI", Adapter: "responses", DefaultModel: "gpt-5.4",
		Endpoint: modelprovider.EndpointConfig{DefaultBaseURL: baseURL, APIKeyEnv: "TEST_OPENAI_API_KEY"},
		Models: []modelprovider.ModelCard{
			{ID: "gpt-5.4"},
			{ID: "gpt-4.1", Parameters: map[string]modelprovider.ParameterRule{
				"temperature": {Supported: true, Type: "number", Min: &min, Max: &max, Step: &step, Default: &defaultValue},
			}},
		},
	}
}

func TestOpenAIResponsesAdapterParsesText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Errorf("path = %q, want /responses", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("authorization header was not set")
		}
		var request openAIResponsesRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if request.Model != "gpt-5.4" || request.Instructions != "be concise" || len(request.Input) != 1 {
			t.Errorf("request = %#v", request)
		}
		if request.Temperature != nil {
			t.Error("temperature must be omitted for GPT-5 Responses models")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello from openai"}]}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Input:  "hello",
		Config: dto.AgentConfig{Provider: "openai", ModelID: "gpt-5.4", SystemPrompt: "be concise", Temperature: 0.4},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if response.Text != "hello from openai" {
		t.Fatalf("text = %q", response.Text)
	}
}

func TestOpenAIResponsesAdapterParsesFunctionCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request openAIResponsesRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(request.Tools) != 1 || request.Tools[0].Name != "current_time" {
			t.Errorf("tools = %#v", request.Tools)
		}
		_, _ = w.Write([]byte(`{"output":[{"type":"function_call","id":"fc_1","call_id":"call_1","name":"current_time","arguments":"{\"timezone\":\"Asia/Shanghai\"}"}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Input:  "time?",
		Config: dto.AgentConfig{Provider: "openai", ModelID: "gpt-5.4"},
		Tools:  []dto.ToolDefinition{{Name: "current_time", Parameters: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if len(response.ToolCalls) != 1 || response.ToolCalls[0].ID != "call_1" || response.ToolCalls[0].Arguments["timezone"] != "Asia/Shanghai" {
		t.Fatalf("tool calls = %#v", response.ToolCalls)
	}
}

func TestOpenAIResponsesAdapterSendsFunctionCallOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request openAIResponsesRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(request.Input) != 3 {
			t.Errorf("input count = %d, want 3", len(request.Input))
		} else {
			call := request.Input[1]
			output := request.Input[2]
			if call.Type != "function_call" || call.CallID != "call_1" || call.Name != "current_time" || call.Arguments != `{"timezone":"Asia/Shanghai"}` {
				t.Errorf("function call input = %#v", call)
			}
			if output.Type != "function_call_output" || output.CallID != "call_1" || output.Output != "10:00" {
				t.Errorf("function output input = %#v", output)
			}
		}
		_, _ = w.Write([]byte(`{"output_text":"It is 10:00."}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Config: dto.AgentConfig{Provider: "openai", ModelID: "gpt-5.4"},
		Messages: []dto.Message{
			{Role: "user", Content: "time?"},
			{Role: "assistant", ToolCallID: "call_1", ToolName: "current_time", ToolArguments: map[string]any{"timezone": "Asia/Shanghai"}},
			{Role: "tool", ToolCallID: "call_1", ToolName: "current_time", Content: "10:00"},
		},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if response.Text != "It is 10:00." {
		t.Fatalf("text = %q", response.Text)
	}
}

func TestOpenAIResponsesAdapterListsModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Errorf("path = %q, want /models", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"o3"},{"id":"gpt-5.4"}]}`))
	}))
	defer server.Close()

	adapter := newTestAdapter(t, server)
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels returned error: %v", err)
	}
	if len(models) != 2 || models[0] != "gpt-5.4" || models[1] != "o3" {
		t.Fatalf("models = %#v", models)
	}
}

func TestOpenAIResponsesAdapterDoesNotMockWhenUnconfigured(t *testing.T) {
	t.Setenv("TEST_OPENAI_API_KEY", "")
	adapter, newErr := New(testManifest("https://api.openai.com/v1"), http.DefaultClient)
	if newErr != nil {
		t.Fatalf("New returned error: %v", newErr)
	}
	_, err := adapter.Invoke(context.Background(), dto.InvokeRequest{})
	if err == nil {
		t.Fatal("Invoke should fail when OpenAI credentials are absent")
	}
}
