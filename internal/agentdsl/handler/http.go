// Package handler exposes Agent DSL draft and publish HTTP endpoints.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/httpapi"
	"ontofly/internal/tenancy"
)

// AgentDSLService manages draft and published Agent definitions.
type AgentDSLService interface {
	CreateAgent(ctx context.Context, request dto.CreateAgentRequest) (*dto.AgentDefinition, error)
	GetDraft(ctx context.Context, agentID string) (*dto.AgentDefinition, error)
	UpdateDraft(ctx context.Context, agentID string, request dto.UpdateDraftRequest) (*dto.AgentDefinition, error)
	Publish(ctx context.Context, agentID string) (*dto.Version, error)
	ListVersions(ctx context.Context, agentID string) ([]dto.Version, error)
	Rollback(ctx context.Context, agentID string, request dto.RollbackRequest) (*dto.AgentDefinition, error)
	ArchiveAgent(ctx context.Context, agentID string) error
	ListAgents(ctx context.Context) ([]dto.AgentSummary, error)
	GetSystemAgent(ctx context.Context, agentID string) (*dto.AgentDefinition, error)
	UpdateSystemAgentDraft(ctx context.Context, agentID string, request dto.UpdateDraftRequest) (*dto.AgentDefinition, error)
	PublishSystemAgent(ctx context.Context, agentID string) (*dto.Version, error)
}

// Handler routes Agent DSL HTTP requests.
type Handler struct {
	service AgentDSLService
	apiKey  string
}

// New creates an Agent DSL HTTP handler.
func New(service AgentDSLService, apiKey string) *Handler {
	return &Handler{
		service: service,
		apiKey:  apiKey,
	}
}

// ServeHTTP handles draft, publish, version, and rollback requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !h.authorized(r) {
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	// GET /agents (or /agents/) lists all agents in the space.
	if h.isListPath(r.URL.Path) {
		if r.Method == http.MethodPost {
			h.handleCreate(w, r)
		} else {
			h.handleList(w, r)
		}
		return
	}

	agentID, action, ok := h.parsePath(r.URL.Path)
	if !ok {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}

	switch action {
	case "resource":
		h.handleArchive(w, r, agentID)
	case "draft":
		h.handleDraft(w, r, agentID)
	case "publish":
		h.handlePublish(w, r, agentID)
	case "versions":
		h.handleVersions(w, r, agentID)
	case "rollback":
		h.handleRollback(w, r, agentID)
	default:
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

// ServePlatformHTTP exposes system Agent management only to platform admins.
func (h *Handler) ServePlatformHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !h.authorized(r) {
		httpapi.WriteError(w, r, http.StatusUnauthorized, httpapi.CodeUnauthorized, "unauthorized")
		return
	}
	if _, err := tenancy.RequirePlatformAdmin(r.Context()); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	agentID, action, ok := parsePlatformPath(r.URL.Path)
	if !ok {
		httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
		return
	}
	switch action {
	case "get":
		if r.Method != http.MethodGet {
			h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		definition, err := h.service.GetSystemAgent(r.Context(), agentID)
		if err != nil {
			h.writeServiceError(w, r, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"definition": definition})
	case "draft":
		if r.Method != http.MethodPut {
			h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		defer func() { _ = r.Body.Close() }()
		var request dto.UpdateDraftRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid json body")
			return
		}
		definition, err := h.service.UpdateSystemAgentDraft(r.Context(), agentID, request)
		if err != nil {
			h.writeServiceError(w, r, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"definition": definition})
	case "publish":
		if r.Method != http.MethodPost {
			h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		version, err := h.service.PublishSystemAgent(r.Context(), agentID)
		if err != nil {
			h.writeServiceError(w, r, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"version": version})
	}
}

func (h *Handler) handleCreate(w http.ResponseWriter, r *http.Request) {
	defer func() { _ = r.Body.Close() }()
	var request dto.CreateAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid json body")
		return
	}
	definition, err := h.service.CreateAgent(r.Context(), request)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, map[string]any{"definition": definition})
}

func (h *Handler) handleArchive(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodDelete {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if err := h.service.ArchiveAgent(r.Context(), agentID); err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) handleDraft(w http.ResponseWriter, r *http.Request, agentID string) {
	switch r.Method {
	case http.MethodGet:
		definition, err := h.service.GetDraft(r.Context(), agentID)
		if err != nil {
			h.writeServiceError(w, r, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"definition": definition})
	case http.MethodPost, http.MethodPut:
		defer func() {
			closeErr := r.Body.Close()
			if closeErr != nil {
				_ = closeErr
			}
		}()
		var request dto.UpdateDraftRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
			return
		}
		definition, err := h.service.UpdateDraft(r.Context(), agentID, request)
		if err != nil {
			h.writeServiceError(w, r, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"definition": definition})
	default:
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (h *Handler) handlePublish(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodPost {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	version, err := h.service.Publish(r.Context(), agentID)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"version": version})
}

func (h *Handler) handleVersions(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	versions, err := h.service.ListVersions(r.Context(), agentID)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func (h *Handler) handleRollback(w http.ResponseWriter, r *http.Request, agentID string) {
	if r.Method != http.MethodPost {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	defer func() {
		closeErr := r.Body.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()
	var request dto.RollbackRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	definition, err := h.service.Rollback(r.Context(), agentID, request)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"definition": definition})
}

func (h *Handler) handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	agents, err := h.service.ListAgents(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, tenancy.ErrUnauthenticated),
		errors.Is(err, tenancy.ErrForbidden),
		errors.Is(err, tenancy.ErrNotFound),
		errors.Is(err, tenancy.ErrConflict):
		httpapi.WriteServiceError(w, r, err)
	default:
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
	}
}

func (h *Handler) isListPath(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	return len(parts) == 1 && parts[0] == "agents"
}

func (h *Handler) parsePath(path string) (string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[0] == "agents" && parts[1] != "" {
		return parts[1], "resource", true
	}
	if len(parts) == 3 && parts[0] == "agents" && parts[1] != "" {
		return parts[1], parts[2], true
	}
	return "", "", false
}

func parsePlatformPath(path string) (string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 &&
		parts[0] == "platform" &&
		parts[1] == "system-agents" &&
		parts[2] != "" {
		return parts[2], "get", true
	}
	if len(parts) == 4 &&
		parts[0] == "platform" &&
		parts[1] == "system-agents" &&
		parts[2] != "" &&
		(parts[3] == "draft" || parts[3] == "publish") {
		return parts[2], parts[3], true
	}
	return "", "", false
}

func (h *Handler) authorized(r *http.Request) bool {
	if h.apiKey == "" {
		return true
	}
	return r.Header.Get("X-API-Key") == h.apiKey
}

func (h *Handler) setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
}

func (h *Handler) writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	encoder := json.NewEncoder(w)
	if err := encoder.Encode(payload); err != nil {
		_ = fmt.Errorf("encode response: %w", err)
	}
}
