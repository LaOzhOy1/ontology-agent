package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"ontofly/internal/auth"
	"ontofly/internal/httpapi"
	"ontofly/internal/requestidentity"
)

// recordedRequest captures one HTTP call seen by the fake MCP server.
type recordedRequest struct {
	method    string
	apiKey    string
	username  string
	token     string
	auth      string
	requestID string
	params    any
}

// fakeMCPHandler answers JSON-RPC requests like a real MCP HTTP server and
// records the API key header of each request.
type fakeMCPHandler struct {
	mu       sync.Mutex
	requests []recordedRequest
}

func (h *fakeMCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request jsonRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	h.requests = append(h.requests, recordedRequest{
		method: request.Method, apiKey: r.Header.Get("X-API-Key"),
		username:  r.Header.Get(requestidentity.HeaderUsername),
		token:     r.Header.Get(requestidentity.HeaderToken),
		auth:      r.Header.Get("Authorization"),
		requestID: r.Header.Get(httpapi.RequestIDHeader),
		params:    request.Params,
	})
	h.mu.Unlock()

	var result json.RawMessage
	switch request.Method {
	case "initialize":
		result = json.RawMessage(`{"protocolVersion":"2024-11-05","capabilities":{},"serverInfo":{"name":"fake","version":"0.0.1"}}`)
	case "tools/list":
		result = json.RawMessage(`{"tools":[{"name":"lookup_ontology","description":"Looks up ontology terms","inputSchema":{"type":"object"}}]}`)
	case "tools/call":
		result = json.RawMessage(`{"content":[{"type":"text","text":"found: enterprise"}],"isError":false}`)
	default:
		writeRPCError(w, request.ID, -32601, "method not found")
		return
	}
	writeRPCResult(w, request.ID, result)
}

func (h *fakeMCPHandler) apiKeys() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	keys := make([]string, 0, len(h.requests))
	for _, request := range h.requests {
		keys = append(keys, request.apiKey)
	}
	return keys
}

func (h *fakeMCPHandler) snapshot() []recordedRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]recordedRequest(nil), h.requests...)
}

func writeRPCResult(w http.ResponseWriter, id int64, result json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id int64, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

func TestMCPHTTPTransportFullFlow(t *testing.T) {
	handler := &fakeMCPHandler{}
	server := httptest.NewServer(handler)
	defer server.Close()

	pool := NewMCPPool([]MCPServerConfig{{
		ID:        "ontology-service",
		Transport: "http",
		URL:       server.URL,
		APIKey:    "secret-key",
	}})
	defer func() {
		if err := pool.Close(); err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
	}()

	tools, err := pool.ListTools(context.Background(), "ontology-service")
	if err != nil {
		t.Fatalf("ListTools returned error: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "lookup_ontology" {
		t.Fatalf("tools = %#v, want lookup_ontology", tools)
	}

	ctx := auth.ContextWithUser(requestContext(t, "builder-request-123"), &auth.UserContext{
		Username: "ada", RawToken: "user-token",
	})
	result, err := pool.CallTool(ctx, "ontology-service", "lookup_ontology", map[string]any{"q": "enterprise"})
	if err != nil {
		t.Fatalf("CallTool returned error: %v", err)
	}
	if result != "found: enterprise" {
		t.Fatalf("result = %q, want %q", result, "found: enterprise")
	}

	// Every request must carry the configured API key, and initialize must
	// have run exactly once across the two pool calls.
	keys := handler.apiKeys()
	if len(keys) != 3 {
		t.Fatalf("server saw %d requests, want 3 (initialize + tools/list + tools/call)", len(keys))
	}
	for _, key := range keys {
		if key != "secret-key" {
			t.Fatalf("X-API-Key = %q, want %q", key, "secret-key")
		}
	}
	requests := handler.snapshot()
	for _, request := range requests[:2] {
		if request.username != "" || request.token != "" || request.auth != "" {
			t.Fatalf("%s unexpectedly received user credentials", request.method)
		}
	}
	call := requests[2]
	if call.method != "tools/call" ||
		call.username != "ada" ||
		call.token != "user-token" ||
		call.auth != "Bearer user-token" ||
		call.requestID != "builder-request-123" {
		t.Fatalf("tools/call headers = %#v", call)
	}
	params, _ := call.params.(map[string]any)
	arguments, _ := params["arguments"].(map[string]any)
	if _, exists := arguments["username"]; exists {
		t.Fatalf("credentials leaked into tool arguments: %#v", arguments)
	}
	if _, exists := arguments["token"]; exists {
		t.Fatalf("credentials leaked into tool arguments: %#v", arguments)
	}
}

func requestContext(t *testing.T, requestID string) context.Context {
	t.Helper()
	var result context.Context
	handler := httpapi.RequestIDMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		result = r.Context()
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(httpapi.RequestIDHeader, requestID)
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if result == nil {
		t.Fatal("request context was not captured")
	}
	return result
}

func TestMCPHTTPTransportRejectsIncompleteAuthenticatedIdentity(t *testing.T) {
	transport, err := newHTTPTransport(MCPServerConfig{ID: "ontology-service", Transport: "http", URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("newHTTPTransport returned error: %v", err)
	}
	ctx := auth.ContextWithUser(context.Background(), &auth.UserContext{Username: "ada"})
	if _, err := transport.Call(ctx, "tools/call", map[string]any{}); err == nil ||
		!strings.Contains(err.Error(), "missing preferred_username or bearer token") {
		t.Fatalf("Call error = %v", err)
	}
}

func TestMCPHTTPTransportPropagatesRPCError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request jsonRPCRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if request.Method == "initialize" {
			writeRPCResult(w, request.ID, json.RawMessage(`{}`))
			return
		}
		writeRPCError(w, request.ID, -32000, "ontology backend unavailable")
	}))
	defer server.Close()

	transport, err := newHTTPTransport(MCPServerConfig{ID: "ontology-service", Transport: "http", URL: server.URL})
	if err != nil {
		t.Fatalf("newHTTPTransport returned error: %v", err)
	}
	if _, err := transport.Call(context.Background(), "tools/list", map[string]any{}); err == nil ||
		!strings.Contains(err.Error(), "jsonrpc error -32000: ontology backend unavailable") {
		t.Fatalf("Call error = %v, want jsonrpc error -32000 propagation", err)
	}
}

func TestMCPHTTPTransportReportsHTTPFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream exploded", http.StatusInternalServerError)
	}))
	defer server.Close()

	transport, err := newHTTPTransport(MCPServerConfig{ID: "ontology-service", Transport: "http", URL: server.URL})
	if err != nil {
		t.Fatalf("newHTTPTransport returned error: %v", err)
	}
	_, err = transport.Call(context.Background(), "initialize", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "mcp http status 500") {
		t.Fatalf("Call error = %v, want http status 500 with body summary", err)
	}
	if !strings.Contains(err.Error(), "upstream exploded") {
		t.Fatalf("Call error = %v, want truncated body summary", err)
	}
}

func TestMCPHTTPTransportRejectsIDMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeRPCResult(w, 9999, json.RawMessage(`{}`))
	}))
	defer server.Close()

	transport, err := newHTTPTransport(MCPServerConfig{ID: "ontology-service", Transport: "http", URL: server.URL})
	if err != nil {
		t.Fatalf("newHTTPTransport returned error: %v", err)
	}
	if _, err := transport.Call(context.Background(), "initialize", map[string]any{}); err == nil ||
		!strings.Contains(err.Error(), "id mismatch") {
		t.Fatalf("Call error = %v, want id mismatch", err)
	}
}

func TestNewHTTPTransportRequiresURL(t *testing.T) {
	if _, err := newHTTPTransport(MCPServerConfig{ID: "broken", Transport: "http"}); err == nil {
		t.Fatal("newHTTPTransport without url should fail")
	}
}

func TestMCPPoolFactoryFallsBackToStdio(t *testing.T) {
	// An empty transport must still select the stdio factory: launching a
	// nonexistent command proves the factory went down the stdio path.
	pool := NewMCPPool([]MCPServerConfig{{ID: "legacy", Command: "ontofly-no-such-command"}})
	if _, err := pool.ListTools(context.Background(), "legacy"); err == nil ||
		!strings.Contains(err.Error(), "start mcp server") {
		t.Fatalf("ListTools error = %v, want stdio launch failure", err)
	}
}
