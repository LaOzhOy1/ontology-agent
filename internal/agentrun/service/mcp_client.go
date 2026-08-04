// Package service integrates MCP servers as an agent tool source.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// mcpTransport carries a single JSON-RPC 2.0 request/response exchange with an
// MCP server. Implementations own the wire framing (stdio, http, ...).
type mcpTransport interface {
	// Call sends one JSON-RPC request and returns the raw result payload.
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Close() error
}

// MCPTool is one tool advertised by an MCP server.
type MCPTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// mcpClient speaks the MCP tool subset (initialize / tools/list / tools/call)
// over a transport.
type mcpClient struct {
	transport   mcpTransport
	mu          sync.Mutex
	initialized bool
}

func newMCPClient(transport mcpTransport) *mcpClient {
	return &mcpClient{transport: transport}
}

func (c *mcpClient) initialize(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initialized {
		return nil
	}
	_, err := c.transport.Call(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "ontoagent",
			"version": "0.1.0",
		},
	})
	if err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	c.initialized = true
	return nil
}

func (c *mcpClient) listTools(ctx context.Context) ([]MCPTool, error) {
	if err := c.initialize(ctx); err != nil {
		return nil, err
	}
	raw, err := c.transport.Call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("mcp tools/list: %w", err)
	}
	var parsed struct {
		Tools []MCPTool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode tools/list result: %w", err)
	}
	return parsed.Tools, nil
}

func (c *mcpClient) callTool(ctx context.Context, name string, arguments map[string]any) (string, error) {
	if err := c.initialize(ctx); err != nil {
		return "", err
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	raw, err := c.transport.Call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	})
	if err != nil {
		return "", fmt.Errorf("mcp tools/call %q: %w", name, err)
	}
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode tools/call result: %w", err)
	}
	text := ""
	for _, block := range parsed.Content {
		if block.Type != "text" {
			continue
		}
		if text != "" {
			text += "\n"
		}
		text += block.Text
	}
	if parsed.IsError {
		return "", fmt.Errorf("mcp tool %q returned error: %s", name, text)
	}
	return text, nil
}

func (c *mcpClient) close() error {
	return c.transport.Close()
}
