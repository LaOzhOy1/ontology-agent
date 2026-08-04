package service

import (
	"context"
	"encoding/json"
	"testing"
)

// fakeTransport answers MCP calls in-memory without a subprocess.
type fakeTransport struct {
	calls []string
}

func (f *fakeTransport) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	_ = ctx
	_ = params
	f.calls = append(f.calls, method)
	switch method {
	case "initialize":
		return json.RawMessage(`{}`), nil
	case "tools/list":
		return json.RawMessage(`{"tools":[{"name":"echo","description":"Echoes text","inputSchema":{"type":"object"}},{"name":"system_time","description":"Time","inputSchema":{"type":"object"}}]}`), nil
	case "tools/call":
		return json.RawMessage(`{"content":[{"type":"text","text":"echo: hi"}],"isError":false}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (f *fakeTransport) Close() error { return nil }

func TestMCPPoolListsAndCallsTools(t *testing.T) {
	transport := &fakeTransport{}
	pool := newMCPPoolWithFactory(
		[]MCPServerConfig{{ID: "demo", Command: "unused"}},
		func(ctx context.Context, config MCPServerConfig) (mcpTransport, error) {
			return transport, nil
		},
	)

	tools, err := pool.ListTools(context.Background(), "demo")
	if err != nil {
		t.Fatalf("ListTools returned error: %v", err)
	}
	if len(tools) != 2 || tools[0].Name != "echo" {
		t.Fatalf("tools = %#v, want echo + system_time", tools)
	}

	result, err := pool.CallTool(context.Background(), "demo", "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("CallTool returned error: %v", err)
	}
	if result != "echo: hi" {
		t.Fatalf("result = %q, want echo: hi", result)
	}

	// A second server id must be rejected as unconfigured.
	if _, err := pool.ListTools(context.Background(), "missing"); err == nil {
		t.Fatalf("ListTools for unconfigured server should fail")
	}

	// The client is reused: initialize runs once across both calls.
	initializeCount := 0
	for _, method := range transport.calls {
		if method == "initialize" {
			initializeCount++
		}
	}
	if initializeCount != 1 {
		t.Fatalf("initialize called %d times, want 1 (client reuse)", initializeCount)
	}
}
