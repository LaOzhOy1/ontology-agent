// Package handler exposes the business rule CRUD and preview HTTP endpoints.
package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	ontologymodel "ontofly/internal/ontology/model"
	"ontofly/internal/rule/engine"
	"ontofly/internal/rule/model"
	"ontofly/internal/rule/repo"
)

// CapabilityLoader resolves the compiled capability catalog of one published
// ontology version. It is satisfied by *ontology/service.Service.
type CapabilityLoader interface {
	GetCapabilities(ctx context.Context, namespace, ontologyID, version string) (*ontologymodel.CapabilityCatalog, error)
}

type catalogInvalidator interface {
	InvalidateAll()
}

// Handler serves the /rules endpoints.
type Handler struct {
	repo   repo.Repository
	loader CapabilityLoader
	apiKey string
	cache  catalogInvalidator
}

// New wires a rule handler with its storage and catalog loading dependencies.
func New(repo repo.Repository, loader CapabilityLoader, apiKey string) *Handler {
	return &Handler{repo: repo, loader: loader, apiKey: apiKey}
}

// WithCatalogInvalidator evicts runtime MCP catalogs after rule mutations.
func (h *Handler) WithCatalogInvalidator(cache catalogInvalidator) *Handler {
	h.cache = cache
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORS(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 1 && parts[0] == "rules" {
		h.handleCollection(w, r)
		return
	}
	if len(parts) == 2 && parts[0] == "rules" && parts[1] == "preview" {
		h.handlePreview(w, r)
		return
	}
	if len(parts) == 2 && parts[0] == "rules" && parts[1] != "" {
		h.handleRule(w, r, parts[1])
		return
	}
	if len(parts) == 3 && parts[0] == "rules" && parts[1] != "" && parts[2] == "toggle" {
		h.handleToggle(w, r, parts[1])
		return
	}
	h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

// handleCollection serves GET /rules (list all) and POST /rules (create).
func (h *Handler) handleCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rules, err := h.repo.List(r.Context())
		if err != nil {
			h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		defer func() { _ = r.Body.Close() }()
		var rule model.Rule
		if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
			h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		rule.ID = ""
		if rule.Status == "" {
			rule.Status = model.RuleStatusActive
		}
		if err := h.repo.Create(r.Context(), &rule); err != nil {
			h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		h.invalidateCatalogs()
		h.writeJSON(w, http.StatusCreated, map[string]any{"rule": rule})
	default:
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handleRule serves GET/PUT/DELETE /rules/{id}.
func (h *Handler) handleRule(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		rule, err := h.repo.Get(r.Context(), id)
		if err != nil {
			h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
	case http.MethodPut:
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		defer func() { _ = r.Body.Close() }()
		var rule model.Rule
		if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
			h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		rule.ID = id
		if rule.Status == "" {
			rule.Status = model.RuleStatusActive
		}
		if err := h.repo.Update(r.Context(), &rule); err != nil {
			h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		h.invalidateCatalogs()
		h.writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
	case http.MethodDelete:
		if err := h.repo.Delete(r.Context(), id); err != nil {
			h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		h.invalidateCatalogs()
		w.WriteHeader(http.StatusNoContent)
	default:
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

// handleToggle serves POST /rules/{id}/toggle, flipping the rule between
// active and inactive.
func (h *Handler) handleToggle(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	rule, err := h.repo.Get(r.Context(), id)
	if err != nil {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if rule.Status == model.RuleStatusActive {
		rule.Status = model.RuleStatusInactive
	} else {
		rule.Status = model.RuleStatusActive
	}
	if err := h.repo.Update(r.Context(), rule); err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.invalidateCatalogs()
	h.writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (h *Handler) invalidateCatalogs() {
	if h.cache != nil {
		h.cache.InvalidateAll()
	}
}

// previewRequest is the body of POST /rules/preview. Namespace and Version
// are optional; the ontology service applies its own defaults ("default"/"1").
type previewRequest struct {
	Rule       model.Rule `json:"rule"`
	OntologyID string     `json:"ontology_id"`
	Namespace  string     `json:"namespace,omitempty"`
	Version    string     `json:"version,omitempty"`
}

// previewChange describes how one capability or query path would change if
// the previewed rule were active.
type previewChange struct {
	ID      string   `json:"id"`
	URI     string   `json:"uri"`
	Changes []string `json:"changes"`
}

// previewResponse is the diff between the raw catalog and the rule-enhanced
// catalog.
type previewResponse struct {
	AffectedCapabilities []previewChange `json:"affected_capabilities"`
	AffectedPaths        []previewChange `json:"affected_paths"`
}

// handlePreview serves POST /rules/preview: it applies the temporary rule
// from the request on top of the already active rules and returns the diff
// against the raw catalog. Nothing is persisted.
func (h *Handler) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer func() { _ = r.Body.Close() }()
	var request previewRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if strings.TrimSpace(request.OntologyID) == "" {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ontology_id is required"})
		return
	}
	catalog, err := h.loader.GetCapabilities(r.Context(), request.Namespace, request.OntologyID, request.Version)
	if err != nil {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	active, err := h.repo.ListActive(r.Context())
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	trial := request.Rule
	trial.Status = model.RuleStatusActive
	if trial.ID == "" {
		trial.ID = "rule_preview"
	}
	merged := append(append([]model.Rule{}, active...), trial)
	enhanced := engine.ApplyRules(catalog, merged)
	h.writeJSON(w, http.StatusOK, diffCatalogs(catalog, enhanced))
}

// diffCatalogs compares the raw catalog with its rule-enhanced copy and
// reports per-capability and per-path changes.
func diffCatalogs(original, enhanced *ontologymodel.CapabilityCatalog) previewResponse {
	response := previewResponse{AffectedCapabilities: []previewChange{}, AffectedPaths: []previewChange{}}

	enhancedCapabilities := map[string]ontologymodel.QueryCapability{}
	for _, capability := range enhanced.Capabilities {
		enhancedCapabilities[capability.ID] = capability
	}
	originalCapabilities := map[string]ontologymodel.QueryCapability{}
	for _, capability := range original.Capabilities {
		originalCapabilities[capability.ID] = capability
	}
	for _, capability := range original.Capabilities {
		updated, ok := enhancedCapabilities[capability.ID]
		if !ok {
			response.AffectedCapabilities = append(response.AffectedCapabilities, previewChange{
				ID: capability.ID, URI: capability.SubjectClassURI, Changes: []string{"capability hidden"},
			})
			continue
		}
		if changes := capabilityChanges(capability, updated); len(changes) > 0 {
			response.AffectedCapabilities = append(response.AffectedCapabilities, previewChange{
				ID: capability.ID, URI: capability.SubjectClassURI, Changes: changes,
			})
		}
	}
	for _, capability := range enhanced.Capabilities {
		if _, ok := originalCapabilities[capability.ID]; !ok {
			response.AffectedCapabilities = append(response.AffectedCapabilities, previewChange{
				ID: capability.ID, URI: capability.SubjectClassURI, Changes: []string{"capability added"},
			})
		}
	}

	enhancedPaths := map[string]ontologymodel.QueryPath{}
	for _, path := range enhanced.QueryPaths {
		enhancedPaths[path.ID] = path
	}
	originalPaths := map[string]ontologymodel.QueryPath{}
	for _, path := range original.QueryPaths {
		originalPaths[path.ID] = path
	}
	for _, path := range original.QueryPaths {
		if _, ok := enhancedPaths[path.ID]; !ok {
			response.AffectedPaths = append(response.AffectedPaths, previewChange{
				ID: path.ID, URI: path.PredicateURI, Changes: []string{"path hidden"},
			})
		}
	}
	for _, path := range enhanced.QueryPaths {
		originalPath, ok := originalPaths[path.ID]
		if !ok {
			response.AffectedPaths = append(response.AffectedPaths, previewChange{
				ID: path.ID, URI: path.PredicateURI, Changes: []string{"path added"},
			})
			continue
		}
		if originalPath.Verified != path.Verified {
			response.AffectedPaths = append(response.AffectedPaths, previewChange{
				ID: path.ID, URI: path.PredicateURI,
				Changes: []string{fmt.Sprintf("constraint verified overridden to %t", path.Verified)},
			})
		}
	}
	return response
}

// capabilityChanges lists the differences between the original and the
// enhanced version of one capability.
func capabilityChanges(original, enhanced ontologymodel.QueryCapability) []string {
	changes := []string{}
	originalProjections := map[string]ontologymodel.CapabilityProjection{}
	for _, projection := range original.Projections {
		originalProjections[projection.PredicateURI] = projection
	}
	enhancedProjections := map[string]ontologymodel.CapabilityProjection{}
	for _, projection := range enhanced.Projections {
		enhancedProjections[projection.PredicateURI] = projection
		if originalProjection, ok := originalProjections[projection.PredicateURI]; ok {
			if originalProjection.Filterable && !projection.Filterable {
				changes = append(changes, fmt.Sprintf("filter on %s disabled: %s", projection.PredicateURI, projection.FilterDisabledReason))
			}
			continue
		}
		changes = append(changes, fmt.Sprintf("projection %s added", projection.PredicateURI))
	}
	for _, projection := range original.Projections {
		if _, ok := enhancedProjections[projection.PredicateURI]; !ok {
			changes = append(changes, fmt.Sprintf("projection %s hidden", projection.PredicateURI))
		}
	}
	for _, uri := range enhanced.RequiredFilters {
		if !containsString(original.RequiredFilters, uri) {
			changes = append(changes, fmt.Sprintf("required filter %s injected", uri))
		}
	}
	for _, id := range enhanced.QueryPathIDs {
		if !containsString(original.QueryPathIDs, id) {
			changes = append(changes, fmt.Sprintf("query path %s linked", id))
		}
	}
	for _, id := range original.QueryPathIDs {
		if !containsString(enhanced.QueryPathIDs, id) {
			changes = append(changes, fmt.Sprintf("query path %s unlinked", id))
		}
	}
	if original.Verification.MappingValid != enhanced.Verification.MappingValid {
		changes = append(changes, fmt.Sprintf("constraint mapping_valid overridden to %t", enhanced.Verification.MappingValid))
	}
	if original.Verification.DomainRangeValid != enhanced.Verification.DomainRangeValid {
		changes = append(changes, fmt.Sprintf("constraint domain_range_valid overridden to %t", enhanced.Verification.DomainRangeValid))
	}
	return changes
}

// containsString reports whether values contains target.
func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (h *Handler) setCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		_ = fmt.Errorf("encode rule response: %w", err)
	}
}
