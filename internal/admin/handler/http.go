// Package handler exposes administrative tenant APIs.
package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"ontofly/internal/admin/model"
	"ontofly/internal/httpapi"
	"ontofly/internal/tenancy"
)

type AdminService interface {
	ListAgents(context.Context, string, string, int) (model.Page[model.Agent], error)
	ListConversations(context.Context, string, string, string, int) (model.Page[model.Conversation], error)
	ListAuditEvents(context.Context, model.Query, string) (model.Page[model.AuditEvent], error)
}

type Handler struct {
	service AdminService
	apiKey  string
}

func New(service AdminService, apiKey string) *Handler {
	return &Handler{service: service, apiKey: apiKey}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		setCORS(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	setCORS(w)
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		httpapi.WriteError(w, r, http.StatusUnauthorized, httpapi.CodeUnauthorized, "unauthorized")
		return
	}
	if r.Method != http.MethodGet {
		httpapi.WriteError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid limit")
		return
	}
	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	if r.URL.Path == "/admin/audit-events" {
		page, err := h.service.ListAuditEvents(r.Context(), model.Query{
			OrganizationID: strings.TrimSpace(r.URL.Query().Get("organization_id")),
			Action:         strings.TrimSpace(r.URL.Query().Get("action")),
			ResourceType:   strings.TrimSpace(r.URL.Query().Get("resource_type")),
			ResourceID:     strings.TrimSpace(r.URL.Query().Get("resource_id")),
			Limit:          limit,
		}, cursor)
		h.writePage(w, r, page, err)
		return
	}
	organizationID, resource, ok := parseOrganizationPath(r.URL.Path)
	if !ok {
		httpapi.WriteError(w, r, http.StatusNotFound, httpapi.CodeNotFound, "resource not found")
		return
	}
	switch resource {
	case "agents":
		page, err := h.service.ListAgents(r.Context(), organizationID, cursor, limit)
		h.writePage(w, r, page, err)
	case "chats":
		page, err := h.service.ListConversations(
			r.Context(), organizationID, tenancy.ConversationTypeChat, cursor, limit,
		)
		h.writePage(w, r, page, err)
	case "builder":
		page, err := h.service.ListConversations(
			r.Context(), organizationID, tenancy.ConversationTypeBuilder, cursor, limit,
		)
		h.writePage(w, r, page, err)
	}
}

func (h *Handler) writePage(w http.ResponseWriter, r *http.Request, page any, err error) {
	if err != nil {
		if strings.Contains(err.Error(), "invalid cursor") {
			httpapi.WriteError(w, r, http.StatusBadRequest, httpapi.CodeInvalidRequest, "invalid cursor")
			return
		}
		httpapi.WriteServiceError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(page)
}

func parseOrganizationPath(path string) (string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "admin" && parts[1] == "organizations" &&
		parts[2] != "" && (parts[3] == "agents" || parts[3] == "chats") {
		return parts[2], parts[3], true
	}
	if len(parts) == 5 && parts[0] == "admin" && parts[1] == "organizations" &&
		parts[2] != "" && parts[3] == "builder" && parts[4] == "threads" {
		return parts[2], "builder", true
	}
	return "", "", false
}

func parseLimit(value string) (int, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > 100 {
		return 0, tenancy.ErrForbidden
	}
	return limit, nil
}

func setCORS(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key, X-Request-ID, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
}
