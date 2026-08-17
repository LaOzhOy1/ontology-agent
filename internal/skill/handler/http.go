package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"ontofly/internal/skill/dto"
	"ontofly/internal/skill/service"
)

type Handler struct {
	service *service.Service
	apiKey  string
}

func New(s *service.Service, apiKey string) *Handler { return &Handler{service: s, apiKey: apiKey} }

type debugRequest struct {
	Tool      string                `json:"tool"`
	Arguments map[string]any        `json:"arguments"`
	Ontology  *dto.OntologyDocument `json:"ontology,omitempty"`
	Mapping   *dto.OntologyDocument `json:"mapping,omitempty"`
	AgentID   string                `json:"agent_id,omitempty"`
	SessionID string                `json:"session_id,omitempty"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var request debugRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	result, err := h.service.Debug(r.Context(), strings.TrimSpace(request.Tool), request.Arguments, dto.RuntimeContext{AgentID: request.AgentID, SessionID: request.SessionID, Ontology: request.Ontology, Mapping: request.Mapping})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
