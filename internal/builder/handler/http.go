// Package handler exposes the tenant-scoped Builder Thread API.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	builderdto "ontofly/internal/builder/dto"
	builderrepo "ontofly/internal/builder/repo"
	builderservice "ontofly/internal/builder/service"
	"ontofly/internal/httpapi"
	"ontofly/internal/metrics"
	"ontofly/internal/quota"
)

type BuilderService interface {
	Create(context.Context, builderdto.CreateThreadRequest) (*builderdto.Thread, error)
	Get(context.Context, string) (*builderdto.Thread, error)
	List(context.Context, string, string, int) (builderdto.ThreadPage, error)
	ListTurns(context.Context, string, string, int) (builderdto.TurnPage, error)
	Archive(context.Context, string) error
	SendMessage(context.Context, string, builderdto.SendMessageRequest) (<-chan builderdto.StreamEvent, error)
	ResumeRun(context.Context, string, string, builderdto.ResumeRunRequest) (<-chan builderdto.StreamEvent, error)
}

type Handler struct {
	service BuilderService
	apiKey  string
}

func New(service BuilderService, apiKey string) *Handler {
	return &Handler{service: service, apiKey: apiKey}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setCORS(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		httpapi.WriteError(w, r, http.StatusUnauthorized, httpapi.CodeUnauthorized, "unauthorized")
		return
	}
	threadID, runID, action, ok := parsePath(r.URL.Path)
	if !ok {
		httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
		return
	}
	switch action {
	case "collection":
		h.collection(w, r)
	case "resource":
		h.resource(w, r, threadID)
	case "turns":
		h.turns(w, r, threadID)
	case "messages":
		h.messages(w, r, threadID)
	case "resume":
		h.resume(w, r, threadID, runID)
	}
}

func (h *Handler) collection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var request builderdto.CreateThreadRequest
		if err := decodeJSON(w, r, &request); err != nil {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
			return
		}
		thread, err := h.service.Create(r.Context(), request)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"thread": thread})
	case http.MethodGet:
		limit, err := parseLimit(r.URL.Query().Get("limit"))
		if err != nil {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid limit")
			return
		}
		page, err := h.service.List(
			r.Context(), strings.TrimSpace(r.URL.Query().Get("status")),
			strings.TrimSpace(r.URL.Query().Get("cursor")), limit,
		)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	default:
		methodNotAllowed(w, r, "GET, POST")
	}
}

func (h *Handler) resource(w http.ResponseWriter, r *http.Request, threadID string) {
	switch r.Method {
	case http.MethodGet:
		thread, err := h.service.Get(r.Context(), threadID)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"thread": thread})
	case http.MethodDelete:
		if err := h.service.Archive(r.Context(), threadID); err != nil {
			writeServiceError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(w, r, "GET, DELETE")
	}
}

func (h *Handler) turns(w http.ResponseWriter, r *http.Request, threadID string) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, r, "GET")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid limit")
		return
	}
	page, err := h.service.ListTurns(
		r.Context(), threadID, strings.TrimSpace(r.URL.Query().Get("before")), limit,
	)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) messages(w http.ResponseWriter, r *http.Request, threadID string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, "POST")
		return
	}
	var request builderdto.SendMessageRequest
	if err := decodeJSON(w, r, &request); err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
		return
	}
	events, err := h.service.SendMessage(r.Context(), threadID, request)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeSSE(w, r, events)
}

func (h *Handler) resume(w http.ResponseWriter, r *http.Request, threadID, runID string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, "POST")
		return
	}
	var request builderdto.ResumeRunRequest
	if err := decodeJSON(w, r, &request); err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
		return
	}
	events, err := h.service.ResumeRun(r.Context(), threadID, runID, request)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeSSE(w, r, events)
}

func parsePath(path string) (string, string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[0] == "builder" && parts[1] == "threads" {
		return "", "", "collection", true
	}
	if len(parts) == 3 && parts[0] == "builder" && parts[1] == "threads" && parts[2] != "" {
		return parts[2], "", "resource", true
	}
	if len(parts) == 4 && parts[0] == "builder" && parts[1] == "threads" && parts[2] != "" {
		if parts[3] == "turns" {
			return parts[2], "", "turns", true
		}
		if parts[3] == "messages" {
			return parts[2], "", "messages", true
		}
	}
	if len(parts) == 6 && parts[0] == "builder" && parts[1] == "threads" &&
		parts[2] != "" && parts[3] == "runs" && parts[4] != "" && parts[5] == "resume" {
		return parts[2], parts[4], "resume", true
	}
	return "", "", "", false
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	defer func() { _ = r.Body.Close() }()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid json body")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("invalid json body")
	}
	return nil
}

func parseLimit(value string) (int, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > 100 {
		return 0, errors.New("invalid limit")
	}
	return limit, nil
}

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, quota.ErrPayloadTooLarge):
		metrics.IncQuotaDenial()
		httpapi.WriteError(w, r, http.StatusRequestEntityTooLarge, httpapi.CodePayloadTooLarge, "payload too large")
	case errors.Is(err, quota.ErrTooManyRequests):
		metrics.IncQuotaDenial()
		httpapi.WriteError(w, r, http.StatusTooManyRequests, httpapi.CodeQuotaExceeded, "quota exceeded")
	case errors.Is(err, builderservice.ErrInvalidRequest):
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid request")
	case errors.Is(err, builderrepo.ErrActiveRun):
		httpapi.WriteError(w, r, http.StatusConflict, "active_run_exists", "an active run already exists")
	case errors.Is(err, builderrepo.ErrArchivedThread):
		httpapi.WriteError(w, r, http.StatusConflict, "archived_conversation", "Builder Thread is archived")
	case errors.Is(err, builderrepo.ErrBuilderMissing):
		httpapi.WriteError(w, r, http.StatusConflict, "builder_unavailable", "Builder Agent is unavailable")
	default:
		httpapi.WriteServiceError(w, r, err)
	}
}

func writeSSE(w http.ResponseWriter, r *http.Request, events <-chan builderdto.StreamEvent) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		httpapi.WriteError(w, r, http.StatusInternalServerError, httpapi.CodeInternal, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	for event := range events {
		raw, err := json.Marshal(event)
		if err != nil {
			continue
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, raw); err != nil {
			return
		}
		flusher.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request, allow string) {
	w.Header().Set("Allow", allow)
	httpapi.WriteError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
}

func setCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key, X-Request-ID, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
}
