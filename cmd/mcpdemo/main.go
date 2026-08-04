// Command mcpdemo is a minimal stdio MCP server used for local integration
// testing. It speaks newline-delimited JSON-RPC 2.0 and exposes two trivial
// tools (echo, system_time) so the engine's MCP path can be validated without
// any external MCP server or network access.
package main

import (
	"bufio"
	"encoding/json"
	"os"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      int64     `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func main() {
	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)
	defer func() { _ = writer.Flush() }()

	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		if len(line) == 0 {
			continue
		}
		var request rpcRequest
		if err := json.Unmarshal(line, &request); err != nil {
			continue
		}
		// Notifications (no id) get no response.
		if request.ID == nil {
			continue
		}
		result, rpcErr := handle(request)
		response := rpcResponse{JSONRPC: "2.0", ID: *request.ID, Result: result, Error: rpcErr}
		data, err := json.Marshal(response)
		if err != nil {
			continue
		}
		_, _ = writer.Write(append(data, '\n'))
		_ = writer.Flush()
	}
}

func handle(request rpcRequest) (any, *rpcError) {
	switch request.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "mcpdemo", "version": "0.1.0"},
		}, nil
	case "tools/list":
		return map[string]any{"tools": toolDefs()}, nil
	case "tools/call":
		return callTool(request.Params)
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + request.Method}
	}
}

func toolDefs() []map[string]any {
	return []map[string]any{
		{
			"name":        "echo",
			"description": "Echoes back the provided text.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{"type": "string"},
				},
				"required": []string{"text"},
			},
		},
		{
			"name":        "system_time",
			"description": "Returns the current server time in RFC3339.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func callTool(params json.RawMessage) (any, *rpcError) {
	var parsed struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &parsed); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params"}
	}
	switch parsed.Name {
	case "echo":
		text, _ := parsed.Arguments["text"].(string)
		return textResult("echo: " + text), nil
	case "system_time":
		return textResult(time.Now().UTC().Format(time.RFC3339)), nil
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + parsed.Name}
	}
}

func textResult(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
		"isError": false,
	}
}
