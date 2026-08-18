package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// recordedRequest captures one HTTP call seen by the fake MCP server.
type recordedRequest struct {
	method string
	apiKey string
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
	h.requests = append(h.requests, recordedRequest{method: request.Method, apiKey: r.Header.Get("X-API-Key")})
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

	result, err := pool.CallTool(context.Background(), "ontology-service", "lookup_ontology", map[string]any{"q": "enterprise"})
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
