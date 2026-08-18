package service

import (
	"context"
	"fmt"
	"sync"
)

// transportFactory builds a transport for one configured MCP server. It is a
// field so tests can inject fakes without launching subprocesses.
type transportFactory func(ctx context.Context, config MCPServerConfig) (mcpTransport, error)

// MCPPool lazily starts and reuses one MCP client per configured server id.
type MCPPool struct {
	configs map[string]MCPServerConfig
	factory transportFactory
	mu      sync.Mutex
	clients map[string]*mcpClient
}

// NewMCPPool creates a pool over the given server configs. Each config picks
// its transport: "http" uses newHTTPTransport, anything else (including the
// empty default) uses stdio.
func NewMCPPool(configs []MCPServerConfig) *MCPPool {
	byID := make(map[string]MCPServerConfig, len(configs))
	for _, config := range configs {
		byID[config.ID] = config
	}
	return &MCPPool{
		configs: byID,
		clients: map[string]*mcpClient{},
		factory: func(ctx context.Context, config MCPServerConfig) (mcpTransport, error) {
			if config.Transport == "http" {
				return newHTTPTransport(config)
			}
			return newStdioTransport(ctx, config)
		},
	}
}

// newMCPPoolWithFactory is the test seam for injecting fake transports.
func newMCPPoolWithFactory(configs []MCPServerConfig, factory transportFactory) *MCPPool {
	pool := NewMCPPool(configs)
	pool.factory = factory
	return pool
}

func (p *MCPPool) client(ctx context.Context, serverID string) (*mcpClient, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if client, ok := p.clients[serverID]; ok {
		return client, nil
	}
	config, ok := p.configs[serverID]
	if !ok {
		return nil, fmt.Errorf("mcp server %q is not configured", serverID)
	}
	transport, err := p.factory(ctx, config)
	if err != nil {
		return nil, err
	}
	client := newMCPClient(transport)
	p.clients[serverID] = client
	return client, nil
}

// ListTools returns tools advertised by one MCP server.
func (p *MCPPool) ListTools(ctx context.Context, serverID string) ([]MCPTool, error) {
	client, err := p.client(ctx, serverID)
	if err != nil {
		return nil, err
	}
	return client.listTools(ctx)
}

// CallTool dispatches one tool call to the owning MCP server.
func (p *MCPPool) CallTool(ctx context.Context, serverID string, name string, arguments map[string]any) (string, error) {
	client, err := p.client(ctx, serverID)
	if err != nil {
		return "", err
	}
	return client.callTool(ctx, name, arguments)
}

// Close shuts down every started MCP client.
func (p *MCPPool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var firstErr error
	for id, client := range p.clients {
		if err := client.close(); err != nil && firstErr == nil {
			firstErr = err
		}
		delete(p.clients, id)
	}
	return firstErr
}
