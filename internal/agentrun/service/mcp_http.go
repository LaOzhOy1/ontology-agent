package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"ontofly/internal/auth"
	"ontofly/internal/httpapi"
	"ontofly/internal/requestidentity"
)

// defaultHTTPTimeoutMS bounds one HTTP MCP call when the config does not set
// an explicit timeout.
const defaultHTTPTimeoutMS = 30000

// maxHTTPResponseBody caps how much of an MCP HTTP response is read, so a
// misbehaving server cannot exhaust memory.
const maxHTTPResponseBody = 4 << 20

// httpTransport carries JSON-RPC 2.0 over HTTP POST: each Call is one HTTP
// request/response exchange against the configured URL.
type httpTransport struct {
	url    string
	apiKey string
	client *http.Client
	nextID int64
}

// newHTTPTransport builds an HTTP transport for one configured MCP server.
func newHTTPTransport(config MCPServerConfig) (*httpTransport, error) {
	if config.URL == "" {
		return nil, fmt.Errorf("mcp server %q: http transport requires url", config.ID)
	}
	timeoutMS := config.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = defaultHTTPTimeoutMS
	}
	return &httpTransport{
		url:    config.URL,
		apiKey: config.APIKey,
		client: &http.Client{Timeout: time.Duration(timeoutMS) * time.Millisecond},
	}, nil
}

// Call POSTs one JSON-RPC request and decodes the matching response. HTTP
// non-2xx statuses, JSON-RPC error objects, and response id mismatches are
// surfaced as errors.
func (t *httpTransport) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := atomic.AddInt64(&t.nextID, 1)
	payload, err := json.Marshal(jsonRPCRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, fmt.Errorf("encode jsonrpc request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build http request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if t.apiKey != "" {
		request.Header.Set("X-API-Key", t.apiKey)
	}
	if method == "tools/call" {
		if err := attachRequestIdentity(ctx, request.Header); err != nil {
			return nil, err
		}
	}
	response, err := t.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("post jsonrpc request: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxHTTPResponseBody))
	if err != nil {
		return nil, fmt.Errorf("read jsonrpc response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("mcp http status %d: %s", response.StatusCode, truncateForError(string(body), 256))
	}
	var rpcResponse jsonRPCResponse
	if err := json.Unmarshal(body, &rpcResponse); err != nil {
		return nil, fmt.Errorf("decode jsonrpc response: %w", err)
	}
	if rpcResponse.ID != id {
		return nil, fmt.Errorf("jsonrpc id mismatch: sent %d, got %d", id, rpcResponse.ID)
	}
	if rpcResponse.Error != nil {
		return nil, fmt.Errorf("jsonrpc error %d: %s", rpcResponse.Error.Code, rpcResponse.Error.Message)
	}
	return rpcResponse.Result, nil
}

func attachRequestIdentity(ctx context.Context, headers http.Header) error {
	user := auth.UserFromContext(ctx)
	if user == nil {
		return nil
	}
	username := strings.TrimSpace(user.Username)
	token := strings.TrimSpace(user.RawToken)
	if username == "" || token == "" {
		return fmt.Errorf("authenticated user is missing preferred_username or bearer token")
	}
	headers.Set(requestidentity.HeaderUsername, username)
	headers.Set(requestidentity.HeaderToken, token)
	headers.Set("Authorization", "Bearer "+token)
	if requestID := httpapi.RequestIDFromContext(ctx); requestID != "" {
		headers.Set(httpapi.RequestIDHeader, requestID)
	}
	return nil
}

// Close releases idle HTTP connections; the transport owns no other resources.
func (t *httpTransport) Close() error {
	t.client.CloseIdleConnections()
	return nil
}

// truncateForError shortens a server response body for inclusion in errors.
func truncateForError(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}
