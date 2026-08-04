// Package modelprovider defines the provider registry and its non-secret model metadata.
package modelprovider

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Manifest is the single source of truth for one model provider's public
// metadata. It contains environment variable names, never credential values.
type Manifest struct {
	ID           string         `json:"id" yaml:"id"`
	Label        string         `json:"label" yaml:"label"`
	Order        int            `json:"-" yaml:"order"`
	Adapter      string         `json:"adapter" yaml:"adapter"`
	Endpoint     EndpointConfig `json:"-" yaml:"endpoint"`
	EnvFallbacks []EnvFallback  `json:"-" yaml:"env_fallbacks"`
	DefaultModel string         `json:"default_model" yaml:"default_model"`
	Discovery    DiscoveryRules `json:"-" yaml:"discovery"`
	Models       []ModelCard    `json:"models" yaml:"models"`
}

// EndpointConfig maps provider settings to process environment variables.
type EndpointConfig struct {
	DefaultBaseURL  string `yaml:"default_base_url"`
	APIKeyEnv       string `yaml:"api_key_env"`
	BaseURLEnv      string `yaml:"base_url_env"`
	DefaultModelEnv string `yaml:"default_model_env"`
}

// EnvFallback supplies aliases only when all When entries match.
type EnvFallback struct {
	When            map[string]string `yaml:"when"`
	APIKeyEnv       string            `yaml:"api_key_env"`
	BaseURLEnv      string            `yaml:"base_url_env"`
	DefaultModelEnv string            `yaml:"default_model_env"`
}

// DiscoveryRules filter the vendor /models response down to usable text models.
type DiscoveryRules struct {
	IncludePatterns []string `yaml:"include_patterns"`
	ExcludePatterns []string `yaml:"exclude_patterns"`
}

// ModelCard describes public capabilities and editable parameters for one model.
type ModelCard struct {
	ID             string                   `json:"id" yaml:"id"`
	Label          string                   `json:"label,omitempty" yaml:"label,omitempty"`
	Capabilities   map[string]bool          `json:"capabilities,omitempty" yaml:"capabilities,omitempty"`
	Parameters     map[string]ParameterRule `json:"parameters,omitempty" yaml:"parameters,omitempty"`
	MetadataSource string                   `json:"metadata_source,omitempty" yaml:"-"`
}

// ParameterRule drives both safe adapter serialization and frontend controls.
type ParameterRule struct {
	Supported bool     `json:"supported" yaml:"supported"`
	Type      string   `json:"type,omitempty" yaml:"type,omitempty"`
	Min       *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max       *float64 `json:"max,omitempty" yaml:"max,omitempty"`
	Step      *float64 `json:"step,omitempty" yaml:"step,omitempty"`
	Default   *float64 `json:"default,omitempty" yaml:"default,omitempty"`
}

// RuntimeConfig is the resolved secret-bearing configuration held in memory.
// It is intentionally never serialized by the provider catalog endpoint.
type RuntimeConfig struct {
	APIKey       string
	BaseURL      string
	DefaultModel string
}

// LoadManifests loads every .yaml/.yml provider manifest from a directory.
func LoadManifests(directory string) ([]Manifest, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("read model provider directory: %w", err)
	}
	manifests := make([]Manifest, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		if extension != ".yaml" && extension != ".yml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(directory, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read model provider manifest %q: %w", entry.Name(), err)
		}
		var manifest Manifest
		if err := yaml.Unmarshal(data, &manifest); err != nil {
			return nil, fmt.Errorf("decode model provider manifest %q: %w", entry.Name(), err)
		}
		if err := manifest.Validate(); err != nil {
			return nil, fmt.Errorf("validate model provider manifest %q: %w", entry.Name(), err)
		}
		if seen[manifest.ID] {
			return nil, fmt.Errorf("duplicate model provider id %q", manifest.ID)
		}
		seen[manifest.ID] = true
		manifests = append(manifests, manifest)
	}
	sort.SliceStable(manifests, func(left, right int) bool {
		if manifests[left].Order == manifests[right].Order {
			return manifests[left].ID < manifests[right].ID
		}
		return manifests[left].Order < manifests[right].Order
	})
	if len(manifests) == 0 {
		return nil, fmt.Errorf("no model provider manifests found in %q", directory)
	}
	return manifests, nil
}

// Validate rejects incomplete manifests during startup instead of failing on a run.
func (m Manifest) Validate() error {
	if strings.TrimSpace(m.ID) == "" {
		return fmt.Errorf("id is required")
	}
	if strings.TrimSpace(m.Label) == "" {
		return fmt.Errorf("label is required")
	}
	if strings.TrimSpace(m.Adapter) == "" {
		return fmt.Errorf("adapter is required")
	}
	if strings.TrimSpace(m.Endpoint.DefaultBaseURL) == "" {
		return fmt.Errorf("endpoint.default_base_url is required")
	}
	if strings.TrimSpace(m.Endpoint.APIKeyEnv) == "" {
		return fmt.Errorf("endpoint.api_key_env is required")
	}
	if strings.TrimSpace(m.DefaultModel) == "" {
		return fmt.Errorf("default_model is required")
	}
	models := map[string]bool{}
	for index, model := range m.Models {
		if strings.TrimSpace(model.ID) == "" {
			return fmt.Errorf("models[%d].id is required", index)
		}
		if models[model.ID] {
			return fmt.Errorf("duplicate model id %q", model.ID)
		}
		models[model.ID] = true
		for name, parameter := range model.Parameters {
			if err := parameter.validate(name); err != nil {
				return fmt.Errorf("model %q: %w", model.ID, err)
			}
		}
	}
	if !models[m.DefaultModel] {
		return fmt.Errorf("default model %q is not declared in models", m.DefaultModel)
	}
	for _, pattern := range append(append([]string(nil), m.Discovery.IncludePatterns...), m.Discovery.ExcludePatterns...) {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("invalid discovery pattern %q: %w", pattern, err)
		}
	}
	return nil
}

func (p ParameterRule) validate(name string) error {
	if !p.Supported {
		return nil
	}
	if p.Type == "" {
		return fmt.Errorf("parameter %q type is required when supported", name)
	}
	if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
		return fmt.Errorf("parameter %q min exceeds max", name)
	}
	return nil
}

// Resolve reads the provider's environment contract with primary values taking precedence.
func (m Manifest) Resolve(lookup func(string) (string, bool)) RuntimeConfig {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	result := RuntimeConfig{
		APIKey:       lookupTrimmed(lookup, m.Endpoint.APIKeyEnv),
		BaseURL:      lookupTrimmed(lookup, m.Endpoint.BaseURLEnv),
		DefaultModel: lookupTrimmed(lookup, m.Endpoint.DefaultModelEnv),
	}
	for _, fallback := range m.EnvFallbacks {
		if !environmentMatches(lookup, fallback.When) {
			continue
		}
		if result.APIKey == "" {
			result.APIKey = lookupTrimmed(lookup, fallback.APIKeyEnv)
		}
		if result.BaseURL == "" {
			result.BaseURL = lookupTrimmed(lookup, fallback.BaseURLEnv)
		}
		if result.DefaultModel == "" {
			result.DefaultModel = lookupTrimmed(lookup, fallback.DefaultModelEnv)
		}
	}
	if result.BaseURL == "" {
		result.BaseURL = m.Endpoint.DefaultBaseURL
	}
	result.BaseURL = strings.TrimRight(result.BaseURL, "/")
	if result.DefaultModel == "" {
		result.DefaultModel = m.DefaultModel
	}
	return result
}

func lookupTrimmed(lookup func(string) (string, bool), key string) string {
	if key == "" {
		return ""
	}
	value, _ := lookup(key)
	return strings.TrimSpace(value)
}

func environmentMatches(lookup func(string) (string, bool), conditions map[string]string) bool {
	for key, expected := range conditions {
		value, _ := lookup(key)
		if !strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(expected)) {
			return false
		}
	}
	return true
}

// RecognizesModel applies provider-owned discovery filters.
func (m Manifest) RecognizesModel(modelID string) bool {
	for _, pattern := range m.Discovery.ExcludePatterns {
		if regexp.MustCompile(pattern).MatchString(modelID) {
			return false
		}
	}
	if len(m.Discovery.IncludePatterns) == 0 {
		return true
	}
	for _, pattern := range m.Discovery.IncludePatterns {
		if regexp.MustCompile(pattern).MatchString(modelID) {
			return true
		}
	}
	return false
}

// Model returns a copy of a declared model card.
func (m Manifest) Model(modelID string) (ModelCard, bool) {
	for _, model := range m.Models {
		if model.ID == modelID {
			model.MetadataSource = "manifest"
			return model, true
		}
	}
	return ModelCard{}, false
}

// ReferenceModels returns copies of all model cards in manifest order.
func (m Manifest) ReferenceModels() []ModelCard {
	models := make([]ModelCard, 0, len(m.Models))
	for _, model := range m.Models {
		model.MetadataSource = "manifest"
		models = append(models, model)
	}
	return models
}
