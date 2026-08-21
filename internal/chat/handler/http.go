// Package handler exposes the tenant-scoped Chat HTTP API.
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

	chatdto "ontofly/internal/chat/dto"
	chatrepo "ontofly/internal/chat/repo"
	chatservice "ontofly/internal/chat/service"
	"ontofly/internal/httpapi"
	"ontofly/internal/metrics"
	"ontofly/internal/quota"
)

const maxRequestBody = 1 << 20

type ChatService interface {
	Create(context.Context, chatdto.CreateChatRequest) (*chatdto.Chat, error)
	Get(context.Context, string) (*chatdto.Chat, error)
	List(context.Context, string, string, int) (chatdto.ChatPage, error)
	ListMessages(context.Context, string, string, int) (chatdto.MessagePage, error)
	Archive(context.Context, string) error
	SendMessage(context.Context, string, chatdto.SendMessageRequest) (<-chan chatdto.StreamEvent, error)
	ResumeRun(context.Context, string, string, chatdto.ResumeRunRequest) (<-chan chatdto.StreamEvent, error)
}

type Handler struct {
	service ChatService
	apiKey  string
}

func New(service ChatService, apiKey string) *Handler {
	return &Handler{service: service, apiKey: apiKey}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		httpapi.WriteError(w, r, http.StatusUnauthorized, httpapi.CodeUnauthorized, "unauthorized")
		return
	}

	chatID, runID, action, ok := parsePath(r.URL.Path)
	if !ok {
		httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
		return
	}
	switch action {
	case "collection":
		h.handleCollection(w, r)
	case "resource":
		h.handleResource(w, r, chatID)
	case "messages":
		h.handleMessages(w, r, chatID)
	case "resume":
		h.handleResume(w, r, chatID, runID)
	}
}

func (h *Handler) handleCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var request chatdto.CreateChatRequest
		if err := decodeJSON(w, r, &request); err != nil {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
			return
		}
		chat, err := h.service.Create(r.Context(), request)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"chat": chat})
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
		methodNotAllowed(w, r, http.MethodGet+", "+http.MethodPost)
	}
}

func (h *Handler) handleResource(w http.ResponseWriter, r *http.Request, chatID string) {
	switch r.Method {
	case http.MethodGet:
		chat, err := h.service.Get(r.Context(), chatID)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"chat": chat})
	case http.MethodDelete:
		if err := h.service.Archive(r.Context(), chatID); err != nil {
			writeServiceError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(w, r, http.MethodGet+", "+http.MethodDelete)
	}
}

func (h *Handler) handleMessages(w http.ResponseWriter, r *http.Request, chatID string) {
	switch r.Method {
	case http.MethodGet:
		limit, err := parseLimit(r.URL.Query().Get("limit"))
		if err != nil {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid limit")
			return
		}
		page, err := h.service.ListMessages(
			r.Context(), chatID, strings.TrimSpace(r.URL.Query().Get("before")), limit,
		)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	case http.MethodPost:
		var request chatdto.SendMessageRequest
		if err := decodeJSON(w, r, &request); err != nil {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
			return
		}
		events, err := h.service.SendMessage(r.Context(), chatID, request)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		writeSSE(w, r, events)
	default:
		methodNotAllowed(w, r, http.MethodGet+", "+http.MethodPost)
	}
}

func (h *Handler) handleResume(w http.ResponseWriter, r *http.Request, chatID, runID string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r, http.MethodPost)
		return
	}
	var request chatdto.ResumeRunRequest
	if err := decodeJSON(w, r, &request); err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
		return
	}
	events, err := h.service.ResumeRun(r.Context(), chatID, runID, request)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	writeSSE(w, r, events)
}

func parsePath(path string) (string, string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 1 && parts[0] == "chats" {
		return "", "", "collection", true
	}
	if len(parts) == 2 && parts[0] == "chats" && parts[1] != "" {
		return parts[1], "", "resource", true
	}
	if len(parts) == 3 && parts[0] == "chats" && parts[1] != "" && parts[2] == "messages" {
		return parts[1], "", "messages", true
	}
	if len(parts) == 5 && parts[0] == "chats" && parts[1] != "" &&
		parts[2] == "runs" && parts[3] != "" && parts[4] == "resume" {
		return parts[1], parts[3], "resume", true
	}
	return "", "", "", false
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	defer func() { _ = r.Body.Close() }()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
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
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > 100 {
		return 0, errors.New("invalid limit")
	}
	return limit, nil
}

func writeSSE(w http.ResponseWriter, r *http.Request, events <-chan chatdto.StreamEvent) {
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

func writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, quota.ErrPayloadTooLarge):
		metrics.IncQuotaDenial()
		httpapi.WriteError(w, r, http.StatusRequestEntityTooLarge, httpapi.CodePayloadTooLarge, "payload too large")
	case errors.Is(err, quota.ErrTooManyRequests):
		metrics.IncQuotaDenial()
		httpapi.WriteError(w, r, http.StatusTooManyRequests, httpapi.CodeQuotaExceeded, "quota exceeded")
	case errors.Is(err, chatservice.ErrInvalidRequest):
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid request")
	case errors.Is(err, chatservice.ErrActiveRun):
		httpapi.WriteError(w, r, http.StatusConflict, "active_run_exists", "an active run already exists")
	case errors.Is(err, chatrepo.ErrArchivedChat):
		httpapi.WriteError(w, r, http.StatusConflict, "chat_archived", "chat is archived")
	case errors.Is(err, chatrepo.ErrAgentUnavailable):
		httpapi.WriteError(w, r, http.StatusConflict, "agent_unavailable", "agent is unavailable")
	default:
		httpapi.WriteServiceError(w, r, err)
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

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key, X-Request-ID, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
}
