package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	agentrundto "ontofly/internal/agentrun/dto"
)

type fakeProvider struct {
	manifest   Manifest
	configured bool
	models     []string
	err        error
}

func (f fakeProvider) ID() string           { return f.manifest.ID }
func (f fakeProvider) Manifest() Manifest   { return f.manifest }
func (f fakeProvider) Configured() bool     { return f.configured }
func (f fakeProvider) DefaultModel() string { return f.manifest.DefaultModel }
func (f fakeProvider) ListModels(context.Context) ([]string, error) {
	return f.models, f.err
}
func (f fakeProvider) Invoke(context.Context, agentrundto.InvokeRequest) (*agentrundto.RunAgentResponse, error) {
	return nil, errors.New("not implemented")
}

func TestModelHandlerMergesVendorModelsWithManifestMetadata(t *testing.T) {
	min, max := 0.0, 2.0
	manifest := Manifest{
		ID: "openai", Label: "OpenAI", Adapter: "responses", DefaultModel: "gpt-5.4",
		Endpoint: EndpointConfig{DefaultBaseURL: "https://api.openai.com/v1", APIKeyEnv: "OPENAI_API_KEY"},
		Discovery: DiscoveryRules{
			IncludePatterns: []string{"^gpt-", "^o[0-9]"},
			ExcludePatterns: []string{"(?i)realtime"},
		},
		Models: []ModelCard{{
			ID: "gpt-5.4", Parameters: map[string]ParameterRule{
				"temperature": {Supported: true, Type: "number", Min: &min, Max: &max},
			},
		}},
	}
	registry := NewRegistry()
	if err := registry.Register(fakeProvider{
		manifest: manifest, configured: true,
		models: []string{"gpt-5.4", "gpt-4o-realtime-preview", "o3"},
	}); err != nil {
		t.Fatalf("register provider: %v", err)
	}

	handler := NewModelHandler("key", registry)
	request := httptest.NewRequest(http.MethodGet, "/model-providers", nil)
	request.Header.Set("X-API-Key", "key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var payload struct {
		Providers []modelProviderResponse `json:"providers"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	provider := payload.Providers[0]
	if provider.ModelSource != "vendor_api" || len(provider.Models) != 2 {
		t.Fatalf("provider = %#v", provider)
	}
	if provider.Models[0].ID != "gpt-5.4" || provider.Models[0].MetadataSource != "manifest" {
		t.Fatalf("known model = %#v", provider.Models[0])
	}
	if provider.Models[1].ID != "o3" || provider.Models[1].MetadataSource != "vendor_default" {
		t.Fatalf("unknown model = %#v", provider.Models[1])
	}
}

func TestModelHandlerFallsBackToManifestOnDiscoveryFailure(t *testing.T) {
	manifest := Manifest{
		ID: "deepseek", Label: "DeepSeek", Adapter: "chat_completions", DefaultModel: "deepseek-v4-flash",
		Endpoint: EndpointConfig{DefaultBaseURL: "https://api.deepseek.com", APIKeyEnv: "DEEPSEEK_API_KEY"},
		Models:   []ModelCard{{ID: "deepseek-v4-flash"}},
	}
	registry := NewRegistry()
	_ = registry.Register(fakeProvider{manifest: manifest, configured: true, err: errors.New("vendor unavailable")})
	handler := NewModelHandler("", registry)
	request := httptest.NewRequest(http.MethodGet, "/model-providers", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	var payload struct {
		Providers []modelProviderResponse `json:"providers"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	provider := payload.Providers[0]
	if provider.ModelSource != "reference_yaml" || provider.DiscoveryError == "" || provider.Models[0].ID != "deepseek-v4-flash" {
		t.Fatalf("provider = %#v", provider)
	}
}
