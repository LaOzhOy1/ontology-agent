package modelprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// ModelHandler serves the manifest-backed provider/model catalog used by the editor.
type ModelHandler struct {
	apiKey   string
	registry *Registry
}

// NewModelHandler creates a provider catalog handler.
func NewModelHandler(apiKey string, registry *Registry) *ModelHandler {
	return &ModelHandler{apiKey: apiKey, registry: registry}
}

// ServeHTTP returns a non-secret summary of configured providers and models.
func (h *ModelHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	providers := []modelProviderResponse{}
	if h.registry != nil {
		for _, provider := range h.registry.Providers() {
			providers = append(providers, buildModelProvider(r.Context(), provider))
		}
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"providers": providers})
}

func buildModelProvider(ctx context.Context, provider Provider) modelProviderResponse {
	manifest := provider.Manifest()
	response := modelProviderResponse{
		ID:           manifest.ID,
		Label:        manifest.Label,
		Adapter:      manifest.Adapter,
		APIKeyEnv:    manifest.Endpoint.APIKeyEnv,
		Configured:   provider.Configured(),
		DefaultModel: provider.DefaultModel(),
		Models:       manifest.ReferenceModels(),
		ModelSource:  "reference_yaml",
	}
	if !response.Configured {
		response.Models = moveDefaultFirst(response.Models, response.DefaultModel)
		return response
	}
	discovered, err := provider.ListModels(ctx)
	if err != nil {
		response.DiscoveryError = err.Error()
		response.Models = moveDefaultFirst(response.Models, response.DefaultModel)
		return response
	}
	models := make([]ModelCard, 0, len(discovered))
	seen := map[string]bool{}
	for _, modelID := range discovered {
		modelID = strings.TrimSpace(modelID)
		if modelID == "" || seen[modelID] || !manifest.RecognizesModel(modelID) {
			continue
		}
		seen[modelID] = true
		model, known := manifest.Model(modelID)
		if !known {
			model = ModelCard{ID: modelID, Label: modelID, MetadataSource: "vendor_default"}
		}
		models = append(models, model)
	}
	if len(models) == 0 {
		response.DiscoveryError = "provider API returned models, but none matched the manifest discovery rules"
		response.Models = moveDefaultFirst(response.Models, response.DefaultModel)
		return response
	}
	response.Models = moveDefaultFirst(models, response.DefaultModel)
	response.ModelSource = "vendor_api"
	return response
}

func moveDefaultFirst(models []ModelCard, defaultModel string) []ModelCard {
	result := append([]ModelCard(nil), models...)
	for index, model := range result {
		if model.ID != defaultModel || index == 0 {
			continue
		}
		selected := result[index]
		copy(result[1:index+1], result[0:index])
		result[0] = selected
		break
	}
	return result
}

type modelProviderResponse struct {
	ID             string      `json:"id"`
	Label          string      `json:"label"`
	Adapter        string      `json:"adapter"`
	APIKeyEnv      string      `json:"api_key_env"`
	Configured     bool        `json:"configured"`
	DefaultModel   string      `json:"default_model"`
	Models         []ModelCard `json:"models"`
	ModelSource    string      `json:"model_source"`
	DiscoveryError string      `json:"discovery_error,omitempty"`
}

func (h *ModelHandler) setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
}

func (h *ModelHandler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
