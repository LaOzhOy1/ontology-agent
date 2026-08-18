package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ontofly/internal/requestidentity"
)

type echoTool struct{}

func (echoTool) Definition() ToolDefinition {
	return ToolDefinition{
		Name:        "echo",
		Description: "echoes the text argument",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}},
	}
}

type identityTool struct {
	identity requestidentity.Identity
	ok       bool
}

func (t *identityTool) Definition() ToolDefinition {
	return ToolDefinition{Name: "identity", InputSchema: map[string]any{"type": "object"}}
}

func (t *identityTool) Call(ctx context.Context, _ map[string]any) (any, error) {
	t.identity, t.ok = requestidentity.FromContext(ctx)
	return map[string]any{"ok": t.ok}, nil
}

func (echoTool) Call(_ context.Context, arguments map[string]any) (any, error) {
	text, _ := arguments["text"].(string)
	if text == "fail" {
		return nil, fmt.Errorf("echo failed")
	}
	return map[string]any{"echo": text}, nil
}

func post(t *testing.T, handler http.Handler, apiKey string, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		request.Header.Set("X-API-Key", apiKey)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var decoded map[string]any
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("response is not JSON: %v: %s", err, recorder.Body.String())
		}
	}
	return recorder, decoded
}

func TestContentTypeGuard(t *testing.T) {
	handler := New("", echoTool{})
	for _, contentType := range []string{"", "text/plain", "application/jsonish"} {
		request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("content-type %q status = %d", contentType, recorder.Code)
		}
	}

	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("json with charset status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestRequestBodyLimit(t *testing.T) {
	handler := New("", echoTool{})
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","padding":"` + strings.Repeat("x", 8<<20) + `"}`
	recorder, response := post(t, handler, "", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if response["error"].(map[string]any)["code"].(float64) != codeParseError {
		t.Fatalf("response = %#v", response)
	}
}

func TestInitializeAndToolsList(t *testing.T) {
	handler := New("", echoTool{})

	_, initialize := post(t, handler, "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	result, _ := initialize["result"].(map[string]any)
	if result["protocolVersion"] != ProtocolVersion {
		t.Fatalf("initialize = %v", initialize)
	}
	if _, ok := result["capabilities"].(map[string]any)["tools"]; !ok {
		t.Fatalf("capabilities = %v", result["capabilities"])
	}

	_, list := post(t, handler, "", `{"jsonrpc":"2.0","id":"two","method":"tools/list","params":{}}`)
	if list["id"] != "two" {
		t.Fatalf("id echo = %v", list["id"])
	}
	tools, _ := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", tools)
	}
	tool := tools[0].(map[string]any)
	if tool["name"] != "echo" || tool["inputSchema"].(map[string]any)["type"] != "object" {
		t.Fatalf("tool definition = %v", tool)
	}
}

func TestToolsCallResultShape(t *testing.T) {
	handler := New("", echoTool{})
	_, response := post(t, handler, "", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hello"}}}`)
	result, _ := response["result"].(map[string]any)
	if result["isError"] != false {
		t.Fatalf("result = %v", result)
	}
	content, _ := result["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content = %v", content)
	}
	block := content[0].(map[string]any)
	if block["type"] != "text" || !strings.Contains(block["text"].(string), `"echo":"hello"`) {
		t.Fatalf("block = %v", block)
	}
}

func TestToolsCallErrorStaysInsideResult(t *testing.T) {
	handler := New("", echoTool{})
	recorder, response := post(t, handler, "", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"text":"fail"}}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if response["error"] != nil {
		t.Fatalf("protocol error = %v", response["error"])
	}
	result, _ := response["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("result = %v", result)
	}
	content, _ := result["content"].([]any)
	if !strings.Contains(content[0].(map[string]any)["text"].(string), "echo failed") {
		t.Fatalf("content = %v", content)
	}
}

func TestProtocolErrors(t *testing.T) {
	handler := New("", echoTool{})

	_, unknownMethod := post(t, handler, "", `{"jsonrpc":"2.0","id":5,"method":"resources/list"}`)
	if unknownMethod["error"].(map[string]any)["code"].(float64) != codeMethodNotFound {
		t.Fatalf("unknown method = %v", unknownMethod)
	}

	_, unknownTool := post(t, handler, "", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"nope","arguments":{}}}`)
	if unknownTool["error"].(map[string]any)["code"].(float64) != codeInvalidParams {
		t.Fatalf("unknown tool = %v", unknownTool)
	}

	recorder, badJSON := post(t, handler, "", `{not json`)
	if recorder.Code != http.StatusOK || badJSON["error"].(map[string]any)["code"].(float64) != codeParseError {
		t.Fatalf("bad json = %v %v", recorder.Code, badJSON)
	}
}

func TestAPIKeyGuard(t *testing.T) {
	handler := New("secret", echoTool{})
	recorder, _ := post(t, handler, "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d", recorder.Code)
	}
	recorder, response := post(t, handler, "secret", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if recorder.Code != http.StatusOK || response["result"] == nil {
		t.Fatalf("authorized = %d %v", recorder.Code, response)
	}
}

func TestToolCallReceivesRequestIdentityFromHeaders(t *testing.T) {
	tool := &identityTool{}
	handler := New("secret", tool)
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"identity","arguments":{}}}`,
	))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-API-Key", "secret")
	request.Header.Set(requestidentity.HeaderUsername, "ada")
	request.Header.Set(requestidentity.HeaderToken, "user-token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if !tool.ok || tool.identity.Username != "ada" || tool.identity.Token != "user-token" {
		t.Fatalf("identity = %#v, ok = %v", tool.identity, tool.ok)
	}
}

func TestHandlerRejectsPartialRequestIdentity(t *testing.T) {
	handler := New("secret", echoTool{})
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-API-Key", "secret")
	request.Header.Set(requestidentity.HeaderUsername, "ada")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	handler := New("", echoTool{})
	request := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", recorder.Code)
	}
}
