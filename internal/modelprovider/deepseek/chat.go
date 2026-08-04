// Package deepseek implements the DeepSeek Chat Completions provider.
package deepseek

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

// Adapter calls DeepSeek's OpenAI-compatible Chat Completions API.
// DeepSeek uses this wire protocol for chat, reasoning, and function calling.
type Adapter struct {
	modelprovider.Base
	httpClient *http.Client
}

// New creates a DeepSeek adapter from a provider manifest.
func New(manifest modelprovider.Manifest, httpClient *http.Client) (*Adapter, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	base, err := modelprovider.NewBase(manifest)
	if err != nil {
		return nil, err
	}
	return &Adapter{Base: base, httpClient: httpClient}, nil
}

// Invoke performs one OpenAI-compatible Chat Completions request.
func (a *Adapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("deepseek adapter is not configured: set DEEPSEEK_API_KEY, or set LLM_PROVIDER=deepseek with LLM_API_KEY")
	}

	payload := openAIChatRequest{
		Model:       request.Config.ModelID,
		Messages:    toOpenAIMessages(request),
		Temperature: request.Config.Temperature,
		MaxTokens:   8192,
		Tools:       toOpenAITools(request.Tools),
	}
	if len(payload.Tools) > 0 {
		payload.ToolChoice = "auto"
	}
	if strings.Contains(strings.ToLower(payload.Model), "deepseek-v4") {
		payload.Thinking = &openAIThinkingOptions{Type: "enabled"}
		payload.ReasoningEffort = "high"
	}

	var response openAIChatResponse
	if err := a.doJSON(ctx, http.MethodPost, "/chat/completions", payload, &response); err != nil {
		return nil, err
	}
	if len(response.Choices) == 0 {
		return nil, fmt.Errorf("deepseek response did not contain choices")
	}
	message := response.Choices[0].Message
	toolCalls, err := fromOpenAIToolCalls(message.ToolCalls)
	if err != nil {
		return nil, err
	}
	if len(toolCalls) > 0 {
		return &dto.RunAgentResponse{ToolCalls: toolCalls}, nil
	}
	if strings.TrimSpace(message.Content) == "" {
		return nil, fmt.Errorf("deepseek response did not contain text")
	}
	return &dto.RunAgentResponse{Text: message.Content}, nil
}

// ListModels discovers model IDs exposed by the configured provider.
func (a *Adapter) ListModels(ctx context.Context) ([]string, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("deepseek credentials are not configured")
	}
	var response openAIModelsResponse
	if err := a.doJSON(ctx, http.MethodGet, "/models", nil, &response); err != nil {
		return nil, err
	}
	models := make([]string, 0, len(response.Data))
	seen := map[string]bool{}
	for _, item := range response.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, id)
	}
	sort.Strings(models)
	return models, nil
}

func (a *Adapter) doJSON(ctx context.Context, method string, path string, payload any, target any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encode deepseek request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, a.BaseURL()+path, body)
	if err != nil {
		return fmt.Errorf("create deepseek request: %w", err)
	}
	request.Header.Set("accept", "application/json")
	request.Header.Set("authorization", "Bearer "+a.APIKey())
	if payload != nil {
		request.Header.Set("content-type", "application/json")
	}
	response, err := a.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("send deepseek request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("read deepseek response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		var providerError struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(responseBody, &providerError)
		if providerError.Error.Message != "" {
			return fmt.Errorf("deepseek request failed with status %d: %s", response.StatusCode, providerError.Error.Message)
		}
		return fmt.Errorf("deepseek request failed with status %d", response.StatusCode)
	}
	if err := json.Unmarshal(responseBody, target); err != nil {
		return fmt.Errorf("decode deepseek response: %w", err)
	}
	return nil
}

type openAIChatRequest struct {
	Model           string                 `json:"model"`
	Messages        []openAIChatMessage    `json:"messages"`
	Temperature     float64                `json:"temperature,omitempty"`
	MaxTokens       int                    `json:"max_tokens"`
	Tools           []openAITool           `json:"tools,omitempty"`
	ToolChoice      string                 `json:"tool_choice,omitempty"`
	Thinking        *openAIThinkingOptions `json:"thinking,omitempty"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
}

type openAIThinkingOptions struct {
	Type string `json:"type"`
}

type openAIChatMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAITool struct {
	Type     string             `json:"type"`
	Function openAIFunctionSpec `json:"function"`
}

type openAIFunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message openAIChatMessage `json:"message"`
	} `json:"choices"`
}

type openAIModelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

func toOpenAIMessages(request dto.InvokeRequest) []openAIChatMessage {
	messages := make([]openAIChatMessage, 0, len(request.Messages)+1)
	if strings.TrimSpace(request.Config.SystemPrompt) != "" {
		messages = append(messages, openAIChatMessage{Role: "system", Content: request.Config.SystemPrompt})
	}
	for _, message := range request.Messages {
		switch message.Role {
		case "user":
			messages = append(messages, openAIChatMessage{Role: "user", Content: message.Content})
		case "assistant":
			converted := openAIChatMessage{Role: "assistant", Content: message.Content}
			if message.ToolCallID != "" && message.ToolName != "" {
				arguments := "{}"
				if len(message.ToolArguments) > 0 {
					if encoded, err := json.Marshal(message.ToolArguments); err == nil {
						arguments = string(encoded)
					}
				}
				converted.Content = ""
				converted.ToolCalls = []openAIToolCall{{
					ID:   message.ToolCallID,
					Type: "function",
					Function: openAIFunctionCall{
						Name:      message.ToolName,
						Arguments: arguments,
					},
				}}
			}
			messages = append(messages, converted)
		case "tool":
			messages = append(messages, openAIChatMessage{
				Role:       "tool",
				Content:    message.Content,
				ToolCallID: message.ToolCallID,
				Name:       message.ToolName,
			})
		}
	}
	if len(messages) == 0 || (len(messages) == 1 && messages[0].Role == "system") {
		messages = append(messages, openAIChatMessage{Role: "user", Content: request.Input})
	}
	return messages
}

func toOpenAITools(tools []dto.ToolDefinition) []openAITool {
	result := make([]openAITool, 0, len(tools))
	for _, tool := range tools {
		parameters := tool.Parameters
		if parameters == nil {
			parameters = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		result = append(result, openAITool{
			Type: "function",
			Function: openAIFunctionSpec{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  parameters,
			},
		})
	}
	return result
}

func fromOpenAIToolCalls(calls []openAIToolCall) ([]dto.ToolCall, error) {
	result := make([]dto.ToolCall, 0, len(calls))
	for index, call := range calls {
		arguments := map[string]any{}
		if strings.TrimSpace(call.Function.Arguments) != "" {
			if err := json.Unmarshal([]byte(call.Function.Arguments), &arguments); err != nil {
				return nil, fmt.Errorf("decode deepseek tool arguments for %q: %w", call.Function.Name, err)
			}
		}
		id := call.ID
		if id == "" {
			id = fmt.Sprintf("deepseek_call_%d", index+1)
		}
		result = append(result, dto.ToolCall{ID: id, Name: call.Function.Name, Arguments: arguments})
	}
	return result, nil
}
