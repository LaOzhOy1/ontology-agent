package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMCPHTTPTransportAgainstLiveOntologyService is an opt-in integration
// check: it only runs when ONTOLOGY_MCP_LIVE_URL points at a running ontology
// service (e.g. http://localhost:8081/mcp).
func TestMCPHTTPTransportAgainstLiveOntologyService(t *testing.T) {
	url := os.Getenv("ONTOLOGY_MCP_LIVE_URL")
	if url == "" {
		t.Skip("ONTOLOGY_MCP_LIVE_URL not set")
	}
	pool := NewMCPPool([]MCPServerConfig{{
		ID:        "ontology-service",
		Transport: "http",
		URL:       url,
		APIKey:    os.Getenv("ONTOLOGY_MCP_LIVE_API_KEY"),
		TimeoutMS: 30000,
	}})
	defer func() { _ = pool.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tools, err := pool.ListTools(ctx, "ontology-service")
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"get_query_context", "validate_sparql", "execute_sparql"} {
		if !names[want] {
			t.Fatalf("tool %q missing from tools/list: %#v", want, names)
		}
	}

	result, err := pool.CallTool(ctx, "ontology-service", "get_query_context", map[string]any{
		"ontology_id": "ontobiz-enterprise",
		"version":     "1",
		"question":    "企业的注册资本",
	})
	if err != nil {
		t.Fatalf("CallTool get_query_context: %v", err)
	}
	if !strings.Contains(result, "capabilities") {
		t.Fatalf("unexpected get_query_context result: %.300s", result)
	}
	t.Logf("get_query_context returned %d bytes", len(result))
}
