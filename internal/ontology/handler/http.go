// Package handler exposes ontology ingest and registry HTTP endpoints.
package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"ontofly/internal/ontology/model"
	"ontofly/internal/ontology/service"
	ruleengine "ontofly/internal/rule/engine"
	rulemodel "ontofly/internal/rule/model"
)

type OntologyService interface {
	Ingest(ctx context.Context, request service.IngestRequest) (*model.Record, error)
	List(ctx context.Context, namespace string) ([]model.Record, error)
	Get(ctx context.Context, namespace, ontologyID, version string) (*model.Record, error)
	GetArtifacts(ctx context.Context, namespace, ontologyID, version string) (*model.ArtifactBundle, error)
	GetCapabilities(ctx context.Context, namespace, ontologyID, version string) (*model.CapabilityCatalog, error)
}

// RuleLister is the minimal storage contract needed to preview the
// rule-enhanced catalog. It is satisfied by *rule/repo.FileRepository.
type RuleLister interface {
	ListActive(ctx context.Context) ([]rulemodel.Rule, error)
}

type catalogInvalidator interface {
	InvalidateOntology(namespace, ontologyID, version string)
}

type Handler struct {
	service    OntologyService
	apiKey     string
	ruleLister RuleLister
	cache      catalogInvalidator
}

func New(service OntologyService, apiKey string) *Handler {
	return &Handler{service: service, apiKey: apiKey}
}

// WithRuleLister enables the management-console-only ?apply_rules=true
// preview on the capabilities endpoints. When no lister is configured the
// parameter is ignored and responses stay backward compatible.
func (h *Handler) WithRuleLister(lister RuleLister) *Handler {
	h.ruleLister = lister
	return h
}

// WithCatalogInvalidator evicts runtime MCP catalogs after an ingest.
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
	if len(parts) == 1 && parts[0] == "ontologies" {
		h.handleCollection(w, r)
		return
	}
	if len(parts) == 2 && parts[0] == "ontologies" && parts[1] == "ingest" {
		h.handleIngest(w, r)
		return
	}
	if len(parts) == 2 && parts[0] == "ontologies" && parts[1] == "artifacts" {
		h.handleArtifactQuery(w, r)
		return
	}
	if len(parts) == 2 && parts[0] == "ontologies" && parts[1] == "capabilities" {
		h.handleCapabilityQuery(w, r)
		return
	}
	if len(parts) == 2 && parts[0] == "ontologies" && parts[1] != "" {
		h.handleGet(w, r, parts[1], false)
		return
	}
	if len(parts) == 3 && parts[0] == "ontologies" && parts[1] != "" && parts[2] == "artifacts" {
		h.handleGet(w, r, parts[1], true)
		return
	}
	if len(parts) == 3 && parts[0] == "ontologies" && parts[1] != "" && parts[2] == "capabilities" {
		h.handleCapabilities(w, r, parts[1])
		return
	}
	h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

func (h *Handler) handleCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	query := r.URL.Query()
	if ontologyID := strings.TrimSpace(query.Get("ontology_id")); ontologyID != "" {
		record, err := h.service.Get(r.Context(), query.Get("namespace"), ontologyID, query.Get("version"))
		if err != nil {
			h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"ontology": record})
		return
	}
	records, err := h.service.List(r.Context(), query.Get("namespace"))
	if err != nil {
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ontologies": records})
}

func (h *Handler) handleArtifactQuery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	query := r.URL.Query()
	ontologyID := strings.TrimSpace(query.Get("ontology_id"))
	if ontologyID == "" {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ontology_id is required"})
		return
	}
	bundle, err := h.service.GetArtifacts(r.Context(), query.Get("namespace"), ontologyID, query.Get("version"))
	if err != nil {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"artifacts": bundle})
}

func (h *Handler) handleCapabilityQuery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	query := r.URL.Query()
	ontologyID := strings.TrimSpace(query.Get("ontology_id"))
	if ontologyID == "" {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ontology_id is required"})
		return
	}
	h.writeCapabilities(w, r, ontologyID)
}

func (h *Handler) handleCapabilities(w http.ResponseWriter, r *http.Request, ontologyID string) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	h.writeCapabilities(w, r, ontologyID)
}

func (h *Handler) writeCapabilities(w http.ResponseWriter, r *http.Request, ontologyID string) {
	query := r.URL.Query()
	catalog, err := h.service.GetCapabilities(r.Context(), query.Get("namespace"), ontologyID, query.Get("version"))
	if err != nil {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	// ?apply_rules=true is a read-only preview for the management console
	// (AC-9): the runtime's single rule entry point remains the workflow
	// executor; this path never persists or mutates the stored catalog.
	if query.Get("apply_rules") == "true" && h.ruleLister != nil {
		catalog = ruleengine.EnhanceCatalog(r.Context(), catalog, h.ruleLister)
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"capabilities": catalog})
}

func (h *Handler) handleIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 42<<20)
	defer func() { _ = r.Body.Close() }()
	var request service.IngestRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	record, err := h.service.Ingest(r.Context(), request)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "already exists") {
			status = http.StatusConflict
		}
		h.writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	if h.cache != nil {
		h.cache.InvalidateOntology(record.Namespace, record.OntologyID, record.Version)
	}
	h.writeJSON(w, http.StatusCreated, map[string]any{"ontology": record})
}

func (h *Handler) handleGet(w http.ResponseWriter, r *http.Request, ontologyID string, artifacts bool) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	query := r.URL.Query()
	if artifacts {
		bundle, err := h.service.GetArtifacts(r.Context(), query.Get("namespace"), ontologyID, query.Get("version"))
		if err != nil {
			h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"artifacts": bundle})
		return
	}
	record, err := h.service.Get(r.Context(), query.Get("namespace"), ontologyID, query.Get("version"))
	if err != nil {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"ontology": record})
}

func (h *Handler) setCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		_ = fmt.Errorf("encode ontology response: %w", err)
	}
}
