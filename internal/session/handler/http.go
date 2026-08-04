// Package handler exposes session memory HTTP endpoints.
package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"ontofly/internal/session/dto"
)

// SessionService reads and writes session messages.
type SessionService interface {
	ListMessages(ctx context.Context, sessionID string) ([]dto.Message, error)
	AppendMessage(ctx context.Context, request dto.AppendMessageRequest) (*dto.Message, error)
}

// Handler routes session memory HTTP requests.
type Handler struct {
	service SessionService
	apiKey  string
}

// New creates a session HTTP handler.
func New(service SessionService, apiKey string) *Handler {
	return &Handler{
		service: service,
		apiKey:  apiKey,
	}
}

// ServeHTTP handles session message read and append operations.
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

	sessionID, ok := h.parseSessionPath(r.URL.Path)
	if !ok {
		h.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}

	switch r.Method {
	case http.MethodGet:
		h.listMessages(w, r, sessionID)
	case http.MethodPost:
		h.appendMessage(w, r, sessionID)
	default:
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (h *Handler) listMessages(w http.ResponseWriter, r *http.Request, sessionID string) {
	messages, err := h.service.ListMessages(r.Context(), sessionID)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"messages": messages})
}

func (h *Handler) appendMessage(w http.ResponseWriter, r *http.Request, sessionID string) {
	defer func() {
		closeErr := r.Body.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	var request dto.AppendMessageRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	request.SessionID = sessionID
	message, err := h.service.AppendMessage(r.Context(), request)
	if err != nil {
		h.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.writeJSON(w, http.StatusCreated, message)
}

func (h *Handler) parseSessionPath(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "sessions" && parts[2] == "messages" && parts[1] != "" {
		return parts[1], true
	}
	return "", false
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
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func (h *Handler) writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	encoder := json.NewEncoder(w)
	if err := encoder.Encode(payload); err != nil {
		_ = fmt.Errorf("encode response: %w", err)
	}
}
