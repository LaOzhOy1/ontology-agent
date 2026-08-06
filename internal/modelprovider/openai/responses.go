// Package openai implements the OpenAI Responses provider.
package openai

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

// Adapter calls OpenAI's Responses API. It is deliberately
// separate from the Chat Completions-compatible DeepSeek adapter because
// Responses uses different tool-call and tool-result item shapes.
type Adapter struct {
	modelprovider.Base
	httpClient *http.Client
}

// New creates an OpenAI Responses adapter from a provider manifest.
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

// Invoke performs one Responses API call and returns either text or function calls.
func (a *Adapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("openai adapter is not configured: set OPENAI_API_KEY")
	}
	payload := openAIResponsesRequest{
		Model:           request.Config.ModelID,
		Instructions:    request.Config.SystemPrompt,
		Input:           toOpenAIResponseInput(request),
		Tools:           toOpenAIResponseTools(request.Tools),
		MaxOutputTokens: parameterInt(request.Config.Parameters, "max_tokens", 8192),
	}
	if a.SupportsParameter(payload.Model, "temperature") {
		temperature := request.Config.Temperature
		payload.Temperature = &temperature
	}
	if a.SupportsParameter(payload.Model, "top_p") {
		value := parameterFloat(request.Config.Parameters, "top_p", 1)
		payload.TopP = &value
	}

	var response openAIResponsesResponse
	if err := a.doJSON(ctx, http.MethodPost, "/responses", payload, &response); err != nil {
		return nil, err
	}
	if toolCalls, err := response.ToolCalls(); err != nil {
		return nil, err
	} else if len(toolCalls) > 0 {
		return &dto.RunAgentResponse{ToolCalls: toolCalls}, nil
	}
	text := response.Text()
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("openai response did not contain text")
	}
	return &dto.RunAgentResponse{Text: text}, nil
}

// ListModels discovers model IDs visible to the configured OpenAI account.
func (a *Adapter) ListModels(ctx context.Context) ([]string, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("openai credentials are not configured")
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
			return fmt.Errorf("encode openai request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, a.BaseURL()+path, body)
	if err != nil {
		return fmt.Errorf("create openai request: %w", err)
	}
	request.Header.Set("accept", "application/json")
	request.Header.Set("authorization", "Bearer "+a.APIKey())
	if payload != nil {
		request.Header.Set("content-type", "application/json")
	}
	response, err := a.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("send openai request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("read openai response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		var providerError struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(responseBody, &providerError)
		if providerError.Error.Message != "" {
			return fmt.Errorf("openai request failed with status %d: %s", response.StatusCode, providerError.Error.Message)
		}
		return fmt.Errorf("openai request failed with status %d", response.StatusCode)
	}
	if err := json.Unmarshal(responseBody, target); err != nil {
		return fmt.Errorf("decode openai response: %w", err)
	}
	return nil
}

type openAIResponsesRequest struct {
	Model           string                    `json:"model"`
	Instructions    string                    `json:"instructions,omitempty"`
	Input           []openAIResponseInputItem `json:"input"`
	Tools           []openAIResponseTool      `json:"tools,omitempty"`
	MaxOutputTokens int                       `json:"max_output_tokens"`
	Temperature     *float64                  `json:"temperature,omitempty"`
	TopP            *float64                  `json:"top_p,omitempty"`
}

func parameterFloat(values map[string]float64, key string, fallback float64) float64 {
	if value, ok := values[key]; ok {
		return value
	}
	return fallback
}
func parameterInt(values map[string]float64, key string, fallback int) int {
	if value, ok := values[key]; ok && value > 0 {
		return int(value)
	}
	return fallback
}

type openAIResponseInputItem struct {
	Type      string `json:"type,omitempty"`
	Role      string `json:"role,omitempty"`
	Content   string `json:"content,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	Output    string `json:"output,omitempty"`
}

type openAIResponseTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type openAIResponsesResponse struct {
	OutputText string                     `json:"output_text"`
	Output     []openAIResponseOutputItem `json:"output"`
}

type openAIModelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

type openAIResponseOutputItem struct {
	Type      string                  `json:"type"`
	ID        string                  `json:"id"`
	CallID    string                  `json:"call_id"`
	Name      string                  `json:"name"`
	Arguments string                  `json:"arguments"`
	Content   []openAIResponseContent `json:"content"`
}

type openAIResponseContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func toOpenAIResponseInput(request dto.InvokeRequest) []openAIResponseInputItem {
	items := make([]openAIResponseInputItem, 0, len(request.Messages)+1)
	for _, message := range request.Messages {
		switch message.Role {
		case "user", "assistant":
			if message.Role == "assistant" && message.ToolCallID != "" && message.ToolName != "" {
				arguments := "{}"
				if len(message.ToolArguments) > 0 {
					if encoded, err := json.Marshal(message.ToolArguments); err == nil {
						arguments = string(encoded)
					}
				}
				items = append(items, openAIResponseInputItem{
					Type:      "function_call",
					CallID:    message.ToolCallID,
					Name:      message.ToolName,
					Arguments: arguments,
				})
				continue
			}
			items = append(items, openAIResponseInputItem{Role: message.Role, Content: message.Content})
		case "tool":
			items = append(items, openAIResponseInputItem{
				Type:   "function_call_output",
				CallID: message.ToolCallID,
				Output: message.Content,
			})
		}
	}
	if len(items) == 0 {
		items = append(items, openAIResponseInputItem{Role: "user", Content: request.Input})
	}
	return items
}

func toOpenAIResponseTools(tools []dto.ToolDefinition) []openAIResponseTool {
	result := make([]openAIResponseTool, 0, len(tools))
	for _, tool := range tools {
		parameters := tool.Parameters
		if parameters == nil {
			parameters = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		result = append(result, openAIResponseTool{
			Type:        "function",
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  parameters,
		})
	}
	return result
}

func (r openAIResponsesResponse) ToolCalls() ([]dto.ToolCall, error) {
	calls := []dto.ToolCall{}
	for index, item := range r.Output {
		if item.Type != "function_call" {
			continue
		}
		arguments := map[string]any{}
		if strings.TrimSpace(item.Arguments) != "" {
			if err := json.Unmarshal([]byte(item.Arguments), &arguments); err != nil {
				return nil, fmt.Errorf("decode openai tool arguments for %q: %w", item.Name, err)
			}
		}
		callID := item.CallID
		if callID == "" {
			callID = item.ID
		}
		if callID == "" {
			callID = fmt.Sprintf("openai_call_%d", index+1)
		}
		calls = append(calls, dto.ToolCall{ID: callID, Name: item.Name, Arguments: arguments})
	}
	return calls, nil
}

func (r openAIResponsesResponse) Text() string {
	var builder strings.Builder
	for _, item := range r.Output {
		if item.Type != "message" {
			continue
		}
		for _, content := range item.Content {
			if content.Type != "output_text" || content.Text == "" {
				continue
			}
			if builder.Len() > 0 {
				builder.WriteString("\n")
			}
			builder.WriteString(content.Text)
		}
	}
	if builder.Len() == 0 {
		return r.OutputText
	}
	return builder.String()
}
