package anthropic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/agentrun/dto"
	"ontofly/internal/modelprovider"
)

func anthropicTestManifest(baseURL string) modelprovider.Manifest {
	return modelprovider.Manifest{
		ID: "anthropic", Label: "Claude", Adapter: "messages", DefaultModel: "claude-test",
		Endpoint: modelprovider.EndpointConfig{DefaultBaseURL: baseURL, APIKeyEnv: "TEST_ANTHROPIC_API_KEY"},
		Models:   []modelprovider.ModelCard{{ID: "claude-test"}},
	}
}

func TestAdapterUsesLocalFallbackWhenUnconfigured(t *testing.T) {
	t.Setenv("TEST_ANTHROPIC_API_KEY", "")
	adapter, err := New(anthropicTestManifest("https://api.anthropic.com/v1"), nil, WithLocalFallback(true))
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.Configured() {
		t.Fatal("demo fallback adapter should report runnable")
	}
	response, err := adapter.Invoke(context.Background(), dto.InvokeRequest{
		Messages: []dto.Message{{Role: "user", Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if response.Text != "local fallback response: hello" {
		t.Fatalf("fallback text = %q", response.Text)
	}
}

func TestAdapterRejectsUnconfiguredRequestsByDefault(t *testing.T) {
	t.Setenv("TEST_ANTHROPIC_API_KEY", "")
	adapter, err := New(anthropicTestManifest("https://api.anthropic.com/v1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if adapter.Configured() {
		t.Fatal("unconfigured adapter should not report runnable by default")
	}
	_, err = adapter.Invoke(context.Background(), dto.InvokeRequest{})
	if err == nil || err.Error() != "anthropic adapter is not configured: set ANTHROPIC_API_KEY" {
		t.Fatalf("Invoke error = %v, want missing credential error", err)
	}
}

func TestAdapterListsModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" {
			t.Error("x-api-key header missing")
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-z"},{"id":"claude-a"}]}`))
	}))
	defer server.Close()
	t.Setenv("TEST_ANTHROPIC_API_KEY", "test-key")
	adapter, err := New(anthropicTestManifest(server.URL), server.Client())
	if err != nil {
		t.Fatal(err)
	}
	models, err := adapter.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels returned error: %v", err)
	}
	if len(models) != 2 || models[0] != "claude-a" || models[1] != "claude-z" {
		t.Fatalf("models = %#v", models)
	}
}
