// Package mcpserver implements the MCP protocol (JSON-RPC 2.0 over HTTP
// POST) served by the standalone ontology service. The Agent-side MCP client
// lives in internal/agentrun/service; this package is the server counterpart.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"

	"ontofly/internal/requestidentity"
)

// ProtocolVersion is the MCP protocol revision this server speaks.
const ProtocolVersion = "2024-11-05"

// JSON-RPC 2.0 error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

// Tool is one callable MCP tool registered on the server.
type Tool interface {
	// Definition returns the tools/list entry, including the JSON Schema.
	Definition() ToolDefinition
	// Call executes the tool. A returned error is reported to the caller as a
	// tools/call result with isError=true, not as a protocol error.
	Call(ctx context.Context, arguments map[string]any) (any, error)
}

// ToolDefinition is one tools/list entry per the MCP schema.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Handler serves MCP JSON-RPC 2.0 requests over HTTP POST.
type Handler struct {
	apiKey string
	tools  []Tool
	byName map[string]Tool
}

// New builds a Handler serving the given tools. When apiKey is non-empty,
// every request must carry a matching X-API-Key header, consistent with the
// other handlers of this repository.
func New(apiKey string, tools ...Tool) *Handler {
	handler := &Handler{apiKey: apiKey, tools: tools, byName: map[string]Tool{}}
	for _, tool := range tools {
		handler.byName[tool.Definition().Name] = tool
	}
	return handler
}

// jsonRPCRequest is the inbound JSON-RPC 2.0 envelope. ID is kept raw so
// string and numeric IDs echo back unchanged.
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// jsonRPCResponse is the outbound JSON-RPC 2.0 envelope; exactly one of
// Result or Error is set.
type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// toolCallParams carries the tools/call arguments.
type toolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// toolCallResult matches the content-block shape the Agent-side MCP client
// parses: text blocks plus an isError flag.
type toolCallResult struct {
	Content []toolContentBlock `json:"content"`
	IsError bool               `json:"isError"`
}

type toolContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "content-type must be application/json"})
		return
	}
	identity, hasIdentity, err := requestidentity.FromHeaders(r.Header)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if hasIdentity {
		r = r.WithContext(requestidentity.WithContext(r.Context(), identity))
	}
	var request jsonRPCRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&request); err != nil {
		h.respond(w, nil, nil, &jsonRPCError{Code: codeParseError, Message: "invalid JSON-RPC payload: " + err.Error()})
		return
	}
	if request.JSONRPC != "2.0" || request.Method == "" {
		h.respond(w, request.ID, nil, &jsonRPCError{Code: codeInvalidRequest, Message: "jsonrpc must be \"2.0\" and method is required"})
		return
	}
	switch request.Method {
	case "initialize":
		h.respond(w, request.ID, map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "ontofly-ontology-service", "version": "1.0.0"},
		}, nil)
	case "ping":
		h.respond(w, request.ID, map[string]any{}, nil)
	case "tools/list":
		definitions := make([]ToolDefinition, 0, len(h.tools))
		for _, tool := range h.tools {
			definitions = append(definitions, tool.Definition())
		}
		h.respond(w, request.ID, map[string]any{"tools": definitions}, nil)
	case "tools/call":
		h.handleToolCall(w, r, request)
	default:
		h.respond(w, request.ID, nil, &jsonRPCError{Code: codeMethodNotFound, Message: fmt.Sprintf("method %q not found", request.Method)})
	}
}

// handleToolCall dispatches a tools/call request. Tool failures stay inside
// the result envelope (isError=true, HTTP 200); only protocol-level problems
// (bad params, unknown tool) use the JSON-RPC error field.
func (h *Handler) handleToolCall(w http.ResponseWriter, r *http.Request, request jsonRPCRequest) {
	var params toolCallParams
	if err := json.Unmarshal(request.Params, &params); err != nil {
		h.respond(w, request.ID, nil, &jsonRPCError{Code: codeInvalidParams, Message: "invalid tools/call params: " + err.Error()})
		return
	}
	tool, ok := h.byName[params.Name]
	if !ok {
		h.respond(w, request.ID, nil, &jsonRPCError{Code: codeInvalidParams, Message: fmt.Sprintf("unknown tool %q", params.Name)})
		return
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}
	result, err := tool.Call(r.Context(), params.Arguments)
	if err != nil {
		h.respond(w, request.ID, toolCallResult{
			Content: []toolContentBlock{{Type: "text", Text: err.Error()}},
			IsError: true,
		}, nil)
		return
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		h.respond(w, request.ID, toolCallResult{
			Content: []toolContentBlock{{Type: "text", Text: "encode tool result: " + err.Error()}},
			IsError: true,
		}, nil)
		return
	}
	h.respond(w, request.ID, toolCallResult{
		Content: []toolContentBlock{{Type: "text", Text: string(encoded)}},
		IsError: false,
	}, nil)
}

// respond writes one JSON-RPC response; protocol errors keep HTTP 200 so
// JSON-RPC aware transports can read the error field.
func (h *Handler) respond(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *jsonRPCError) {
	response := jsonRPCResponse{JSONRPC: "2.0", ID: id, Result: result, Error: rpcErr}
	writeJSON(w, http.StatusOK, response)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
