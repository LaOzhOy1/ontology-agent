// Package handler exposes workflow HTTP endpoints.
package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

// WorkflowService runs workflows, single nodes, and resumes suspended runs.
type WorkflowService interface {
	Run(ctx context.Context, agentID string, request workflowdto.RunRequest) (<-chan observabilitymodel.Event, error)
	RunDraft(ctx context.Context, agentID string, request workflowdto.RunRequest) (<-chan observabilitymodel.Event, error)
	RunNode(
		ctx context.Context,
		agentID string,
		nodeID string,
		request workflowdto.RunRequest,
	) (<-chan observabilitymodel.Event, error)
	RunDraftNode(
		ctx context.Context,
		agentID string,
		nodeID string,
		request workflowdto.RunRequest,
	) (<-chan observabilitymodel.Event, error)
	Resume(ctx context.Context, runID string, request workflowdto.ResumeRequest) (<-chan observabilitymodel.Event, error)
}

// Handler routes M1 workflow HTTP requests.
type Handler struct {
	service WorkflowService
	apiKey  string
}

// New creates a workflow HTTP handler.
func New(service WorkflowService, apiKey string) *Handler {
	return &Handler{
		service: service,
		apiKey:  apiKey,
	}
}

// ServeHTTP handles health checks, workflow runs, and single-node debug runs.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
		h.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if !h.authorized(r) {
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method != http.MethodPost {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	agentID, nodeID, draftRun, nodeRun, ok := h.parseAgentPath(r.URL.Path)
	if !ok {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}

	request, err := h.decodeRunRequest(r)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var events <-chan observabilitymodel.Event
	if draftRun && nodeRun {
		events, err = h.service.RunDraftNode(r.Context(), agentID, nodeID, request)
	} else if draftRun {
		events, err = h.service.RunDraft(r.Context(), agentID, request)
	} else if nodeRun {
		events, err = h.service.RunNode(r.Context(), agentID, nodeID, request)
	} else {
		events, err = h.service.Run(r.Context(), agentID, request)
	}
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.writeSSE(w, events)
}

func (h *Handler) authorized(r *http.Request) bool {
	if h.apiKey == "" {
		return true
	}
	return r.Header.Get("X-API-Key") == h.apiKey
}

func (h *Handler) parseAgentPath(path string) (string, string, bool, bool, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "agents" && parts[2] == "run" && parts[1] != "" {
		return parts[1], "", false, false, true
	}
	if len(parts) == 5 &&
		parts[0] == "agents" &&
		parts[2] == "nodes" &&
		parts[4] == "run" &&
		parts[1] != "" &&
		parts[3] != "" {
		return parts[1], parts[3], false, true, true
	}
	if len(parts) == 4 &&
		parts[0] == "agents" &&
		parts[1] != "" &&
		parts[2] == "draft" &&
		parts[3] == "run" {
		return parts[1], "", true, false, true
	}
	if len(parts) == 6 &&
		parts[0] == "agents" &&
		parts[1] != "" &&
		parts[2] == "draft" &&
		parts[3] == "nodes" &&
		parts[4] != "" &&
		parts[5] == "run" {
		return parts[1], parts[4], true, true, true
	}
	return "", "", false, false, false
}

func (h *Handler) setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func (h *Handler) decodeRunRequest(r *http.Request) (workflowdto.RunRequest, error) {
	defer func() {
		closeErr := r.Body.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	var request workflowdto.RunRequest
	decoder := json.NewDecoder(r.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&request); err != nil {
		return workflowdto.RunRequest{}, fmt.Errorf("invalid json body")
	}
	return request, nil
}

func (h *Handler) writeSSE(w http.ResponseWriter, events <-chan observabilitymodel.Event) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		h.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}

	for event := range events {
		data, err := json.Marshal(event)
		if err != nil {
			continue
		}
		eventName := event.Type
		if eventName == "" {
			eventName = "node"
		}
		_, writeErr := fmt.Fprintf(w, "event: %s\n", eventName)
		if writeErr != nil {
			return
		}
		_, writeErr = fmt.Fprintf(w, "data: %s\n\n", data)
		if writeErr != nil {
			return
		}
		flusher.Flush()
	}
}

func (h *Handler) writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	encoder := json.NewEncoder(w)
	if err := encoder.Encode(payload); err != nil {
		_ = err
	}
}
