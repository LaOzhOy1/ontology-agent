// Package health provides system health check endpoints.
package health

import (
	"context"
	"encoding/json"
	"net/http"

	"ontofly/internal/ontology/service"
)

// Handler serves health check endpoints with ontology artifact verification.
type Handler struct {
	ontologyArtifacts service.ArtifactStore
}

// New creates a health check handler.
func New(artifacts service.ArtifactStore) *Handler {
	return &Handler{ontologyArtifacts: artifacts}
}

// ServeHTTP handles health check requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	// Basic health check: /health
	if r.URL.Path == "/health" {
		h.basicHealth(w, r)
		return
	}

	// Detailed readiness check: /health/ready
	if r.URL.Path == "/health/ready" {
		h.readinessCheck(w, r)
		return
	}

	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
}

// basicHealth returns a simple "alive" indicator.
func (h *Handler) basicHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "healthy"})
}

// readinessCheck verifies system readiness including ontology artifacts.
func (h *Handler) readinessCheck(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	response := map[string]any{
		"status": "healthy",
	}

	// Check if ontology artifact store is configured
	if h.ontologyArtifacts == nil {
		response["status"] = "degraded"
		response["warning"] = "ontology artifact store not configured"
		writeJSON(w, http.StatusOK, response)
		return
	}

	// Probe known ontology references to verify artifact availability
	// This checks the default ontology used by example agents
	artifacts := h.probeArtifacts(ctx, []struct {
		namespace  string
		ontologyID string
		version    string
	}{
		{"default", "ontobiz-enterprise", "1"},
	})

	if len(artifacts) > 0 {
		response["ontology_artifacts"] = artifacts
	}

	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) probeArtifacts(ctx context.Context, refs []struct{ namespace, ontologyID, version string }) map[string]string {
	result := map[string]string{}
	for _, ref := range refs {
		key := ref.namespace + "/" + ref.ontologyID + "@" + ref.version
		bundle, err := h.ontologyArtifacts.Get(ctx, ref.namespace, ref.ontologyID, ref.version)
		if err != nil {
			result[key] = "missing: " + err.Error()
		} else if bundle == nil || bundle.Capabilities == nil {
			result[key] = "invalid: capabilities not compiled"
		} else {
			result[key] = "available"
		}
	}
	return result
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
