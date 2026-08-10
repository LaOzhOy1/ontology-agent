package modelprovider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	agentrundto "ontofly/internal/agentrun/dto"
)

// Runtime executes one provider call.
type Runtime interface {
	Invoke(ctx context.Context, request agentrundto.InvokeRequest) (*agentrundto.RunAgentResponse, error)
}

// Provider combines runtime behavior with model discovery and public metadata.
type Provider interface {
	Runtime
	ID() string
	Manifest() Manifest
	Configured() bool
	DefaultModel() string
	ListModels(ctx context.Context) ([]string, error)
}

// Base centralizes manifest-backed environment resolution shared by adapters.
type Base struct {
	manifest Manifest
	runtime  RuntimeConfig
}

// NewBase resolves a validated manifest into provider runtime settings.
func NewBase(manifest Manifest) (Base, error) {
	if err := manifest.Validate(); err != nil {
		return Base{}, err
	}
	return Base{manifest: manifest, runtime: manifest.Resolve(nil)}, nil
}

func (b Base) ID() string           { return b.manifest.ID }
func (b Base) Manifest() Manifest   { return b.manifest }
func (b Base) Configured() bool     { return strings.TrimSpace(b.runtime.APIKey) != "" }
func (b Base) DefaultModel() string { return b.runtime.DefaultModel }
func (b Base) APIKey() string       { return b.runtime.APIKey }
func (b Base) BaseURL() string      { return b.runtime.BaseURL }

// SupportsParameter reports whether a manifest explicitly allows a parameter.
func (b Base) SupportsParameter(modelID string, parameter string) bool {
	model, ok := b.manifest.Model(modelID)
	if !ok {
		return false
	}
	rule, ok := model.Parameters[parameter]
	return ok && rule.Supported
}

// SupportsCapability reports whether a manifest declares a model capability.
func (b Base) SupportsCapability(modelID string, capability string) bool {
	model, ok := b.manifest.Model(modelID)
	if !ok {
		return false
	}
	return model.Capabilities[strings.TrimSpace(capability)]
}

// Registry preserves manifest order and provides one lookup point for runtime and HTTP.
type Registry struct {
	providers map[string]Provider
	order     []string
}

func NewRegistry() *Registry {
	return &Registry{providers: map[string]Provider{}}
}

func (r *Registry) Register(provider Provider) error {
	if provider == nil {
		return fmt.Errorf("provider is nil")
	}
	id := strings.ToLower(strings.TrimSpace(provider.ID()))
	if id == "" {
		return fmt.Errorf("provider id is required")
	}
	if _, exists := r.providers[id]; exists {
		return fmt.Errorf("provider %q is already registered", id)
	}
	r.providers[id] = provider
	r.order = append(r.order, id)
	sort.SliceStable(r.order, func(left, right int) bool {
		leftManifest := r.providers[r.order[left]].Manifest()
		rightManifest := r.providers[r.order[right]].Manifest()
		if leftManifest.Order == rightManifest.Order {
			return leftManifest.ID < rightManifest.ID
		}
		return leftManifest.Order < rightManifest.Order
	})
	return nil
}

func (r *Registry) Get(id string) (Provider, bool) {
	provider, ok := r.providers[strings.ToLower(strings.TrimSpace(id))]
	return provider, ok
}

func (r *Registry) Providers() []Provider {
	providers := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		providers = append(providers, r.providers[id])
	}
	return providers
}

// ValidateSelection applies manifest-owned provider, model, and parameter rules
// to an Agent DSL model selection.
func (r *Registry) ValidateSelection(providerID string, modelID string, temperature float64, parameterValues map[string]float64) error {
	provider, ok := r.Get(providerID)
	if !ok {
		return fmt.Errorf("unsupported provider %q", providerID)
	}
	manifest := provider.Manifest()
	model, declared := manifest.Model(modelID)
	if !declared && !manifest.RecognizesModel(modelID) {
		return fmt.Errorf("model %q is not recognized by provider %q", modelID, providerID)
	}
	if !declared {
		return nil
	}
	values := map[string]float64{"temperature": temperature}
	if parameterValues != nil {
		for name, value := range parameterValues {
			values[name] = value
		}
	}
	for name, value := range values {
		rule, exists := model.Parameters[name]
		if name != "temperature" && (!exists || !rule.Supported) {
			return fmt.Errorf("parameter %q is not supported by model %q", name, modelID)
		}
		if !exists || !rule.Supported {
			continue
		}
		if rule.Min != nil && value < *rule.Min {
			return fmt.Errorf("%s must be at least %g", name, *rule.Min)
		}
		if rule.Max != nil && value > *rule.Max {
			return fmt.Errorf("%s must be at most %g", name, *rule.Max)
		}
	}
	return nil
}
