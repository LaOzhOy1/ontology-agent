package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	agentrundto "ontofly/internal/agentrun/dto"
	agentrunservice "ontofly/internal/agentrun/service"
	"ontofly/internal/skill/dto"
	"ontofly/internal/skill/service"
)

type Handler struct {
	service *service.Service
	apiKey  string
	mcp     MCPDebugger
}

// MCPDebugger exposes the MCP tool subset the debug endpoint needs to run MCP
// server tools directly from the editor.
type MCPDebugger interface {
	ListTools(ctx context.Context, serverID string) ([]agentrunservice.MCPTool, error)
	CallTool(ctx context.Context, serverID string, name string, arguments map[string]any) (string, error)
}

func New(s *service.Service, apiKey string, mcp ...MCPDebugger) *Handler {
	h := &Handler{service: s, apiKey: apiKey}
	if len(mcp) > 0 {
		h.mcp = mcp[0]
	}
	return h
}

type debugRequest struct {
	Tool      string                `json:"tool"`
	Arguments map[string]any        `json:"arguments"`
	ServerID  string                `json:"server_id,omitempty"`
	Binding   *debugOntologyBinding `json:"ontology_binding,omitempty"`
	Ontology  *dto.OntologyDocument `json:"ontology,omitempty"`
	Mapping   *dto.OntologyDocument `json:"mapping,omitempty"`
	AgentID   string                `json:"agent_id,omitempty"`
	SessionID string                `json:"session_id,omitempty"`
}

// debugOntologyBinding carries the workflow-level ontology binding so MCP
// debug calls get the same default arguments as runtime calls.
type debugOntologyBinding struct {
	OntologyID string   `json:"ontology_id"`
	Version    string   `json:"version,omitempty"`
	MappingIDs []string `json:"mapping_ids,omitempty"`
}

func (b *debugOntologyBinding) toRuntime() *agentrundto.OntologyBinding {
	if b == nil {
		return nil
	}
	return &agentrundto.OntologyBinding{OntologyID: b.OntologyID, Version: b.Version, MappingIDs: b.MappingIDs}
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
	if strings.TrimSpace(request.ServerID) != "" {
		h.serveMCPDebug(w, r, request)
		return
	}
	result, err := h.service.Debug(r.Context(), strings.TrimSpace(request.Tool), request.Arguments, dto.RuntimeContext{AgentID: request.AgentID, SessionID: request.SessionID, Ontology: request.Ontology, Mapping: request.Mapping})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// serveMCPDebug runs an MCP server tool directly. The workflow's ontology
// binding is injected as default arguments exactly like a runtime call, so the
// editor only asks for business parameters.
func (h *Handler) serveMCPDebug(w http.ResponseWriter, r *http.Request, request debugRequest) {
	if h.mcp == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mcp tool debugging is not configured"})
		return
	}
	serverID := strings.TrimSpace(request.ServerID)
	toolName := strings.TrimSpace(request.Tool)
	tools, err := h.mcp.ListTools(r.Context(), serverID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var schema map[string]any
	for _, tool := range tools {
		if tool.Name == toolName {
			schema = tool.InputSchema
			break
		}
	}
	if schema == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("tool %q not found on MCP server %q", toolName, serverID)})
		return
	}
	declared := map[string]bool{}
	if properties, ok := schema["properties"].(map[string]any); ok {
		for name := range properties {
			declared[name] = true
		}
	}
	arguments := agentrunservice.InjectOntologyBindingArgs(request.Binding.toRuntime(), declared, request.Arguments)
	content, err := h.mcp.CallTool(r.Context(), serverID, toolName, arguments)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
