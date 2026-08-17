package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

// ResumeHandler serves POST /runs/{run_id}/resume for HITL continuation.
type ResumeHandler struct {
	service WorkflowService
	apiKey  string
}

// NewResumeHandler creates a HITL resume HTTP handler.
func NewResumeHandler(service WorkflowService, apiKey string) *ResumeHandler {
	return &ResumeHandler{service: service, apiKey: apiKey}
}

type resumeRequest struct {
	HumanInput string                  `json:"human_input"`
	Option     workflowdto.HumanOption `json:"option,omitempty"`
}

// ServeHTTP handles a resume request and streams the continued run over SSE.
func (h *ResumeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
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

	runID, ok := h.parseResumePath(r.URL.Path)
	if !ok {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}

	var request resumeRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	events, err := h.service.Resume(r.Context(), runID, workflowdto.ResumeRequest{HumanInput: request.HumanInput, Option: request.Option})
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.writeSSE(w, events)
}

// ResumePath reports whether a path is a resume request.
func ResumePath(path string) bool {
	_, ok := (&ResumeHandler{}).parseResumePath(path)
	return ok
}

func (h *ResumeHandler) parseResumePath(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "runs" && parts[2] == "resume" && parts[1] != "" {
		return parts[1], true
	}
	return "", false
}

func (h *ResumeHandler) authorized(r *http.Request) bool {
	if h.apiKey == "" {
		return true
	}
	return r.Header.Get("X-API-Key") == h.apiKey
}

func (h *ResumeHandler) setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func (h *ResumeHandler) writeSSE(w http.ResponseWriter, events <-chan observabilitymodel.Event) {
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
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, data); err != nil {
			return
		}
		flusher.Flush()
	}
}

func (h *ResumeHandler) writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		_ = err
	}
}
