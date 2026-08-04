// Package anthropic implements the Anthropic Messages provider.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"ontofly/internal/agentrun/dto"
	"ontofly/internal/modelprovider"
)

// Adapter calls the Anthropic Messages API. A deterministic local fallback is
// available only when explicitly enabled for demo environments.
type Adapter struct {
	modelprovider.Base
	httpClient         *http.Client
	allowLocalFallback bool
}

// Option customizes development-only adapter behavior.
type Option func(*Adapter)

// WithLocalFallback explicitly enables the deterministic demo fallback.
func WithLocalFallback(enabled bool) Option {
	return func(adapter *Adapter) {
		adapter.allowLocalFallback = enabled
	}
}

// New creates an Anthropic adapter from a provider manifest.
func New(manifest modelprovider.Manifest, httpClient *http.Client, options ...Option) (*Adapter, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	base, err := modelprovider.NewBase(manifest)
	if err != nil {
		return nil, err
	}
	adapter := &Adapter{Base: base, httpClient: httpClient}
	for _, option := range options {
		option(adapter)
	}
	return adapter, nil
}

// Configured reports whether the adapter can run either against Anthropic or
// through the explicitly enabled demo fallback.
func (a *Adapter) Configured() bool {
	return a.Base.Configured() || a.allowLocalFallback
}

// Invoke performs one agent model call.
func (a *Adapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	if !a.Base.Configured() {
		if !a.allowLocalFallback {
			return nil, fmt.Errorf("anthropic adapter is not configured: set ANTHROPIC_API_KEY")
		}
		timer := time.NewTimer(80 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
		if toolCall, ok := localFallbackToolCall(request); ok {
			return &dto.RunAgentResponse{
				ToolCalls: []dto.ToolCall{toolCall},
			}, nil
		}
		return &dto.RunAgentResponse{
			Text: localFallbackText(request),
		}, nil
	}

	messages := make([]anthropicMessage, 0, len(request.Messages))
	for _, message := range request.Messages {
		role := message.Role
		if role == "tool" {
			// Fold tool results into a user turn so the plain-text message model
			// stays compatible with the Messages API without content blocks.
			role = "user"
		}
		if role != "user" && role != "assistant" {
			continue
		}
		content := message.Content
		if message.Role == "tool" {
			content = "tool_result(" + message.ToolName + "): " + message.Content
		}
		messages = append(messages, anthropicMessage{
			Role:    role,
			Content: content,
		})
	}
	if len(messages) == 0 {
		messages = append(messages, anthropicMessage{
			Role:    "user",
			Content: request.Input,
		})
	}

	payload := anthropicRequest{
		Model:       request.Config.ModelID,
		MaxTokens:   1024,
		System:      request.Config.SystemPrompt,
		Temperature: request.Config.Temperature,
		Messages:    messages,
		Tools:       toAnthropicTools(request.Tools),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode model request: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, a.BaseURL()+"/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create model request: %w", err)
	}
	httpRequest.Header.Set("content-type", "application/json")
	httpRequest.Header.Set("anthropic-version", "2023-06-01")
	httpRequest.Header.Set("x-api-key", a.APIKey())

	httpResponse, err := a.httpClient.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("send model request: %w", err)
	}
	defer func() {
		closeErr := httpResponse.Body.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	responseBody, err := io.ReadAll(httpResponse.Body)
	if err != nil {
		return nil, fmt.Errorf("read model response: %w", err)
	}
	if httpResponse.StatusCode < http.StatusOK || httpResponse.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("model request failed with status %d: %s", httpResponse.StatusCode, string(responseBody))
	}

	var parsed anthropicResponse
	if err := json.Unmarshal(responseBody, &parsed); err != nil {
		return nil, fmt.Errorf("decode model response: %w", err)
	}
	if toolCalls := parsed.ToolCalls(); len(toolCalls) > 0 {
		return &dto.RunAgentResponse{ToolCalls: toolCalls}, nil
	}
	text := parsed.Text()
	if text == "" {
		return nil, fmt.Errorf("model response did not contain text")
	}
	return &dto.RunAgentResponse{Text: text}, nil
}

// ListModels discovers Anthropic model IDs visible to the configured account.
func (a *Adapter) ListModels(ctx context.Context) ([]string, error) {
	if !a.Base.Configured() {
		return nil, fmt.Errorf("anthropic credentials are not configured")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.BaseURL()+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("create anthropic model request: %w", err)
	}
	request.Header.Set("accept", "application/json")
	request.Header.Set("anthropic-version", "2023-06-01")
	request.Header.Set("x-api-key", a.APIKey())
	response, err := a.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("send anthropic model request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read anthropic model response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("anthropic model request failed with status %d", response.StatusCode)
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(responseBody, &payload); err != nil {
		return nil, fmt.Errorf("decode anthropic model response: %w", err)
	}
	models := make([]string, 0, len(payload.Data))
	for _, item := range payload.Data {
		if id := strings.TrimSpace(item.ID); id != "" {
			models = append(models, id)
		}
	}
	sort.Strings(models)
	return models, nil
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Temperature float64            `json:"temperature,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicResponse struct {
	Content []anthropicContent `json:"content"`
}

type anthropicContent struct {
	Type  string         `json:"type"`
	Text  string         `json:"text"`
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
}

func (r anthropicResponse) Text() string {
	var builder strings.Builder
	for _, content := range r.Content {
		if content.Type != "text" {
			continue
		}
		if builder.Len() > 0 {
			builder.WriteString("\n")
		}
		builder.WriteString(content.Text)
	}
	return builder.String()
}

// ToolCalls extracts tool_use content blocks returned by the Messages API.
func (r anthropicResponse) ToolCalls() []dto.ToolCall {
	calls := []dto.ToolCall{}
	for _, content := range r.Content {
		if content.Type != "tool_use" {
			continue
		}
		calls = append(calls, dto.ToolCall{
			ID:        content.ID,
			Name:      content.Name,
			Arguments: content.Input,
		})
	}
	return calls
}

func toAnthropicTools(tools []dto.ToolDefinition) []anthropicTool {
	if len(tools) == 0 {
		return nil
	}
	result := make([]anthropicTool, 0, len(tools))
	for _, tool := range tools {
		schema := tool.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		result = append(result, anthropicTool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: schema,
		})
	}
	return result
}

// lastUserInput returns the most recent user turn, which the deterministic
// fallback treats as the driving input for this round.
func lastUserInput(request dto.InvokeRequest) string {
	for index := len(request.Messages) - 1; index >= 0; index-- {
		if request.Messages[index].Role == "user" {
			return request.Messages[index].Content
		}
	}
	return ""
}

func localFallbackText(request dto.InvokeRequest) string {
	if len(request.Messages) > 0 {
		lastMessage := request.Messages[len(request.Messages)-1]
		if lastMessage.Role == "tool" {
			return "local fallback tool result: " + lastMessage.Content
		}
	}
	input := lastUserInput(request)
	normalized := strings.ToLower(input)
	if strings.Contains(normalized, "what did i") ||
		strings.Contains(normalized, "刚才") ||
		strings.Contains(normalized, "说了什么") {
		for index := len(request.Messages) - 2; index >= 0; index-- {
			message := request.Messages[index]
			if message.Role == "user" && strings.TrimSpace(message.Content) != "" {
				return "local fallback memory: you previously said " + message.Content
			}
		}
	}
	return "local fallback response: " + input
}

func localFallbackToolCall(request dto.InvokeRequest) (dto.ToolCall, bool) {
	if len(request.Messages) > 0 && request.Messages[len(request.Messages)-1].Role == "tool" {
		return dto.ToolCall{}, false
	}
	available := make(map[string]bool, len(request.Tools))
	for _, tool := range request.Tools {
		available[tool.Name] = true
	}
	input := lastUserInput(request)
	normalized := strings.ToLower(input)

	if available["human_handoff"] &&
		(strings.Contains(normalized, "approve") ||
			strings.Contains(normalized, "confirm") ||
			strings.Contains(normalized, "delete") ||
			strings.Contains(normalized, "确认") ||
			strings.Contains(normalized, "审批") ||
			strings.Contains(normalized, "需要人工")) {
		return dto.ToolCall{
			ID:   nextFallbackID(),
			Name: "human_handoff",
			Arguments: map[string]any{
				"prompt": "Please confirm before continuing: " + input,
			},
		}, true
	}
	if available["current_time"] &&
		(strings.Contains(normalized, "time") || strings.Contains(normalized, "now") || strings.Contains(normalized, "几点")) {
		return dto.ToolCall{
			ID:        nextFallbackID(),
			Name:      "current_time",
			Arguments: map[string]any{},
		}, true
	}
	if available["simple_calculator"] &&
		(strings.Contains(normalized, "calculate") || strings.Contains(normalized, "计算")) {
		return dto.ToolCall{
			ID:   nextFallbackID(),
			Name: "simple_calculator",
			Arguments: map[string]any{
				"expression": extractExpression(input),
			},
		}, true
	}
	if available["echo"] && (strings.Contains(normalized, "echo") || strings.Contains(normalized, "回显")) {
		return dto.ToolCall{
			ID:        nextFallbackID(),
			Name:      "echo",
			Arguments: map[string]any{"text": input},
		}, true
	}
	if available["system_time"] &&
		(strings.Contains(normalized, "system time") || strings.Contains(normalized, "系统时间") || strings.Contains(normalized, "mcp")) {
		return dto.ToolCall{
			ID:        nextFallbackID(),
			Name:      "system_time",
			Arguments: map[string]any{},
		}, true
	}
	return dto.ToolCall{}, false
}

var fallbackIDCounter int64

func nextFallbackID() string {
	fallbackIDCounter++
	return fmt.Sprintf("fallback_%d", fallbackIDCounter)
}

func extractExpression(input string) string {
	fields := strings.Fields(input)
	for _, field := range fields {
		if strings.ContainsAny(field, "+-*/") {
			return strings.Trim(field, ".,;:!?")
		}
	}
	return "1+1"
}
