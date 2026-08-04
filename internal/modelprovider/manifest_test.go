package modelprovider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadProjectManifests(t *testing.T) {
	directory := filepath.Join("..", "..", "configs", "model_providers")
	manifests, err := LoadManifests(directory)
	if err != nil {
		t.Fatalf("LoadManifests returned error: %v", err)
	}
	if len(manifests) != 3 || manifests[0].ID != "anthropic" || manifests[1].ID != "openai" || manifests[2].ID != "deepseek" {
		t.Fatalf("manifests = %#v", manifests)
	}
}

func TestManifestResolveUsesConditionalFallbackWithoutOverridingPrimary(t *testing.T) {
	manifest := Manifest{
		ID: "deepseek", Label: "DeepSeek", Adapter: "chat_completions", DefaultModel: "deepseek-v4-flash",
		Endpoint: EndpointConfig{
			DefaultBaseURL: "https://api.deepseek.com", APIKeyEnv: "DEEPSEEK_API_KEY",
			BaseURLEnv: "DEEPSEEK_BASE_URL", DefaultModelEnv: "DEEPSEEK_MODEL",
		},
		EnvFallbacks: []EnvFallback{{
			When: map[string]string{"LLM_PROVIDER": "deepseek"}, APIKeyEnv: "LLM_API_KEY", BaseURLEnv: "LLM_BASE_URL", DefaultModelEnv: "LLM_MODEL",
		}},
		Models: []ModelCard{{ID: "deepseek-v4-flash"}},
	}
	values := map[string]string{
		"LLM_PROVIDER": "deepseek", "LLM_API_KEY": "fallback-key", "LLM_BASE_URL": "https://fallback.example/", "LLM_MODEL": "fallback-model",
		"DEEPSEEK_API_KEY": "primary-key",
	}
	resolved := manifest.Resolve(func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	})
	if resolved.APIKey != "primary-key" || resolved.BaseURL != "https://fallback.example" || resolved.DefaultModel != "fallback-model" {
		t.Fatalf("resolved = %#v", resolved)
	}
}

func TestManifestFilesDoNotDeclareCredentialValues(t *testing.T) {
	directory := filepath.Join("..", "..", "configs", "model_providers")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() == 0 {
			t.Fatalf("manifest %q is empty", entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(directory, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ToLower(string(data))
		if strings.Contains(text, "api_key:") || strings.Contains(text, "access_token:") || strings.Contains(text, "secret:") {
			t.Fatalf("manifest %q appears to declare a credential value", entry.Name())
		}
	}
}

func TestRegistryValidatesManifestModelParameters(t *testing.T) {
	manifests, err := LoadManifests(filepath.Join("..", "..", "configs", "model_providers"))
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	for _, manifest := range manifests {
		base, err := NewBase(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := registry.Register(fakeManifestProvider{Base: base}); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.ValidateSelection("anthropic", "claude-3-5-sonnet-latest", 1.5); err == nil {
		t.Fatal("Anthropic temperature above manifest max should fail")
	}
	if err := registry.ValidateSelection("openai", "gpt-5.4", 1.5); err != nil {
		t.Fatalf("unsupported GPT-5 temperature field should be ignored by validation: %v", err)
	}
	if err := registry.ValidateSelection("unknown", "model", 0.3); err == nil {
		t.Fatal("unknown provider should fail")
	}
}
