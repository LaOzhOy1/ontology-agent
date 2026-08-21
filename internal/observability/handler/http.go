// Package handler exposes trace query HTTP endpoints.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ontofly/internal/httpapi"
	"ontofly/internal/observability/dto"
	observabilityservice "ontofly/internal/observability/service"
)

// TraceService reads execution traces.
type TraceService interface {
	ListTrace(ctx context.Context, runID, organizationID string) ([]dto.TraceEvent, error)
	ListRuns(ctx context.Context, query dto.RunQuery) (dto.RunList, error)
	GetRun(ctx context.Context, runID, organizationID string) (*dto.RunDetail, error)
}

// Handler routes trace query requests.
type Handler struct {
	service TraceService
	apiKey  string
}

// New creates an observability HTTP handler.
func New(service TraceService, apiKey string) *Handler {
	return &Handler{
		service: service,
		apiKey:  apiKey,
	}
}

// ServeHTTP handles trace query requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !h.authorized(r) {
		httpapi.WriteError(w, r, http.StatusUnauthorized, httpapi.CodeUnauthorized, "unauthorized")
		return
	}
	if r.Method != http.MethodGet {
		httpapi.WriteError(w, r, http.StatusMethodNotAllowed, httpapi.CodeInvalidRequest, "method not allowed")
		return
	}

	if r.URL.Path == "/logs/runs" || r.URL.Path == "/logs/runs/" {
		h.listRuns(w, r)
		return
	}
	if runID, ok := h.parseRunDetailPath(r.URL.Path); ok {
		h.getRun(w, r, runID)
		return
	}
	if runID, ok := h.parseTracePath(r.URL.Path); ok {
		events, err := h.service.ListTrace(
			r.Context(), runID, strings.TrimSpace(r.URL.Query().Get("organization_id")),
		)
		if err != nil {
			h.writeServiceError(w, r, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"events": events})
		return
	}
	httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
}

func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	query, err := parseRunQuery(r)
	if err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, err.Error())
		return
	}
	result, err := h.service.ListRuns(r.Context(), query)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, result)
}

func (h *Handler) getRun(w http.ResponseWriter, r *http.Request, runID string) {
	detail, err := h.service.GetRun(
		r.Context(), runID, strings.TrimSpace(r.URL.Query().Get("organization_id")),
	)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.writeJSON(w, http.StatusOK, detail)
}

func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, observabilityservice.ErrRunNotFound) {
		httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
		return
	}
	httpapi.WriteServiceError(w, r, err)
}

func parseRunQuery(r *http.Request) (dto.RunQuery, error) {
	values := r.URL.Query()
	page, err := parsePositiveInt(values.Get("page"), "page")
	if err != nil {
		return dto.RunQuery{}, err
	}
	pageSize, err := parsePositiveInt(values.Get("page_size"), "page_size")
	if err != nil {
		return dto.RunQuery{}, err
	}
	startAt, err := parseOptionalTime(values.Get("start"), "start")
	if err != nil {
		return dto.RunQuery{}, err
	}
	endAt, err := parseOptionalTime(values.Get("end"), "end")
	if err != nil {
		return dto.RunQuery{}, err
	}
	if startAt != nil && endAt != nil && startAt.After(*endAt) {
		return dto.RunQuery{}, fmt.Errorf("start must not be after end")
	}
	return dto.RunQuery{
		OrganizationID: values.Get("organization_id"),
		AgentID:        values.Get("agent_id"), RunID: values.Get("run_id"), NodeID: values.Get("node_id"),
		Status: values.Get("status"), StartAt: startAt, EndAt: endAt, Page: page, PageSize: pageSize,
	}, nil
}

func parsePositiveInt(value string, name string) (int, error) {
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return parsed, nil
}

func parseOptionalTime(value string, name string) (*time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, fmt.Errorf("%s must use RFC3339 format", name)
	}
	parsed = parsed.UTC()
	return &parsed, nil
}

func (h *Handler) parseTracePath(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "runs" && parts[2] == "trace" && parts[1] != "" {
		return parts[1], true
	}
	return "", false
}

func (h *Handler) parseRunDetailPath(path string) (string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "logs" && parts[1] == "runs" && parts[2] != "" {
		return parts[2], true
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
