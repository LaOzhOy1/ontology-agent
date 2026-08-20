// Package deepseek implements the DeepSeek Chat Completions provider.
package deepseek

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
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

// streamIdleTimeout is the maximum silence tolerated on a streaming response:
// if no SSE chunk arrives within this window the stream is considered dead.
// Streaming responses have no total deadline because reasoning models can
// legitimately stream for several minutes.
const streamIdleTimeout = 120 * time.Second

// NewHTTPClient returns the HTTP client used for DeepSeek chat requests. It
// deliberately has no total Timeout: SSE streams stay open for the whole
// completion and a whole-request deadline would kill long reasoning streams
// mid-flight. Instead only connection setup and time-to-headers are bounded;
// stream liveness is guarded by the idle watchdog in decodeOpenAIChatStream.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			ResponseHeaderTimeout: 30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

// New creates a DeepSeek adapter from a provider manifest.
func New(manifest modelprovider.Manifest, httpClient *http.Client) (*Adapter, error) {
	if httpClient == nil {
		httpClient = NewHTTPClient()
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
		MaxTokens:   parameterInt(request.Config.Parameters, "max_tokens", 8192),
		Tools:       toOpenAITools(request.Tools),
		Stream:      true,
	}
	if a.SupportsParameter(payload.Model, "top_p") {
		payload.TopP = parameterFloat(request.Config.Parameters, "top_p", 1)
	}
	if len(payload.Tools) > 0 {
		payload.ToolChoice = "auto"
	}
	if request.ResponseFormat != nil && a.SupportsCapability(payload.Model, "structured_output") {
		payload.ResponseFormat = toDeepSeekResponseFormat(request.ResponseFormat)
	}
	if strings.Contains(strings.ToLower(payload.Model), "deepseek-v4") {
		payload.Thinking = &openAIThinkingOptions{Type: "enabled"}
		payload.ReasoningEffort = "high"
	}

	response, err := a.doChat(ctx, payload, request.OnTextDelta, request.OnThinkDelta)
	if err != nil {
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
		return &dto.RunAgentResponse{
			Think:        message.ReasoningContent,
			FinishReason: response.Choices[0].FinishReason,
			ToolCalls:    toolCalls,
		}, nil
	}
	if strings.TrimSpace(message.Content) == "" {
		return nil, fmt.Errorf("deepseek response did not contain text")
	}
	return &dto.RunAgentResponse{
		Text:         message.Content,
		Think:        message.ReasoningContent,
		FinishReason: response.Choices[0].FinishReason,
	}, nil
}

func (a *Adapter) doChat(
	ctx context.Context,
	payload openAIChatRequest,
	onTextDelta dto.TextDeltaHandler,
	onThinkDelta dto.ThinkDeltaHandler,
) (*openAIChatResponse, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode deepseek request: %w", err)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, a.BaseURL()+"/chat/completions", bytes.NewReader(encoded),
	)
	if err != nil {
		return nil, fmt.Errorf("create deepseek request: %w", err)
	}
	request.Header.Set("accept", "text/event-stream")
	request.Header.Set("authorization", "Bearer "+a.APIKey())
	request.Header.Set("content-type", "application/json")

	response, err := a.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("send deepseek request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, decodeDeepSeekHTTPError(response)
	}
	if !strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		var result openAIChatResponse
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			return nil, fmt.Errorf("decode deepseek response: %w", err)
		}
		if len(result.Choices) > 0 {
			if err := validateCompletedFinishReason(result.Choices[0].FinishReason); err != nil {
				return nil, err
			}
		}
		if onTextDelta != nil && len(result.Choices) > 0 && result.Choices[0].Message.Content != "" {
			onTextDelta(result.Choices[0].Message.Content)
		}
		if onThinkDelta != nil && len(result.Choices) > 0 && result.Choices[0].Message.ReasoningContent != "" {
			onThinkDelta(result.Choices[0].Message.ReasoningContent)
		}
		return &result, nil
	}
	watchdog := newIdleWatchdogReader(response.Body, streamIdleTimeout)
	defer watchdog.Stop()
	return decodeOpenAIChatStream(watchdog, onTextDelta, onThinkDelta)
}

// errStreamIdleTimeout is returned by idleWatchdogReader reads after the
// watchdog closed a silently stalled stream.
var errStreamIdleTimeout = errors.New("stream idle timeout exceeded")

// idleWatchdogReader wraps a streaming response body and closes it when no
// bytes arrive for the configured idle timeout. SSE streams legitimately have
// gaps between chunks, but a permanently silent connection (dead proxy, lost
// FIN) must fail fast instead of blocking the tool loop forever.
type idleWatchdogReader struct {
	rc      io.ReadCloser
	timeout time.Duration

	mu           sync.Mutex
	lastActivity time.Time
	expired      bool
	stop         chan struct{}
	stopOnce     sync.Once
}

// newIdleWatchdogReader starts a watchdog over rc. Call Stop when reading is
// done to release the watchdog goroutine.
func newIdleWatchdogReader(rc io.ReadCloser, timeout time.Duration) *idleWatchdogReader {
	watcher := &idleWatchdogReader{
		rc:           rc,
		timeout:      timeout,
		lastActivity: time.Now(),
		stop:         make(chan struct{}),
	}
	go watcher.run()
	return watcher
}

func (w *idleWatchdogReader) run() {
	interval := w.timeout / 10
	if interval > time.Second {
		interval = time.Second
	}
	if interval <= 0 {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-ticker.C:
			w.mu.Lock()
			idle := time.Since(w.lastActivity)
			if idle >= w.timeout && !w.expired {
				w.expired = true
				_ = w.rc.Close()
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
		}
	}
}

func (w *idleWatchdogReader) Read(p []byte) (int, error) {
	n, err := w.rc.Read(p)
	w.mu.Lock()
	if n > 0 {
		w.lastActivity = time.Now()
	}
	expired := w.expired
	w.mu.Unlock()
	if err != nil && expired {
		return n, errStreamIdleTimeout
	}
	return n, err
}

// Stop releases the watchdog goroutine. It does not close the underlying
// stream; ownership of the body stays with the caller.
func (w *idleWatchdogReader) Stop() {
	w.stopOnce.Do(func() { close(w.stop) })
}

func validateCompletedFinishReason(reason string) error {
	switch reason {
	case "", "stop", "tool_calls":
		return nil
	case "length":
		return fmt.Errorf("deepseek response stopped because the token limit was reached")
	case "content_filter":
		return fmt.Errorf("deepseek response stopped by the provider content filter")
	default:
		return fmt.Errorf("deepseek response stopped with unsupported finish reason %q", reason)
	}
}

func decodeDeepSeekHTTPError(response *http.Response) error {
	responseBody, readErr := io.ReadAll(response.Body)
	if readErr != nil {
		return fmt.Errorf("read deepseek error response: %w", readErr)
	}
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

func decodeOpenAIChatStream(reader io.Reader, onTextDelta dto.TextDeltaHandler, onThinkDelta dto.ThinkDeltaHandler) (*openAIChatResponse, error) {
	var content strings.Builder
	var reasoning strings.Builder
	finishReason := ""
	toolCalls := map[int]*openAIToolCall{}
	sawChoice := false
	completed := false
	doneReceived := false
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			doneReceived = true
			break
		}
		var chunk openAIChatStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return nil, fmt.Errorf("decode deepseek stream chunk: %w", err)
		}
		if chunk.Error.Message != "" {
			return nil, fmt.Errorf("deepseek stream failed: %s", chunk.Error.Message)
		}
		for _, choice := range chunk.Choices {
			sawChoice = true
			switch choice.FinishReason {
			case "", "null":
			case "stop", "tool_calls":
				completed = true
				finishReason = choice.FinishReason
			case "length":
				return nil, fmt.Errorf("deepseek stream stopped because the token limit was reached")
			case "content_filter":
				return nil, fmt.Errorf("deepseek stream stopped by the provider content filter")
			default:
				return nil, fmt.Errorf("deepseek stream stopped with unsupported finish reason %q", choice.FinishReason)
			}
			if choice.Delta.ReasoningContent != "" {
				reasoning.WriteString(choice.Delta.ReasoningContent)
				if onThinkDelta != nil {
					onThinkDelta(choice.Delta.ReasoningContent)
				}
			}
			if choice.Delta.Content != "" {
				content.WriteString(choice.Delta.Content)
				if onTextDelta != nil {
					onTextDelta(choice.Delta.Content)
				}
			}
			for _, fragment := range choice.Delta.ToolCalls {
				call := toolCalls[fragment.Index]
				if call == nil {
					call = &openAIToolCall{}
					toolCalls[fragment.Index] = call
				}
				call.ID += fragment.ID
				if fragment.Type != "" {
					call.Type = fragment.Type
				}
				call.Function.Name += fragment.Function.Name
				call.Function.Arguments += fragment.Function.Arguments
			}
		}
	}
	if err := scanner.Err(); err != nil && !completed {
		if errors.Is(err, errStreamIdleTimeout) {
			return nil, fmt.Errorf("read deepseek stream: no data received within %s, stream considered dead", streamIdleTimeout)
		}
		return nil, fmt.Errorf("read deepseek stream: %w", err)
	}
	if !sawChoice {
		return nil, fmt.Errorf("deepseek stream did not contain choices")
	}
	if !doneReceived && !completed {
		return nil, fmt.Errorf("deepseek stream terminated before completion")
	}

	indices := make([]int, 0, len(toolCalls))
	for index := range toolCalls {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	message := openAIChatMessage{Role: "assistant", Content: content.String(), ReasoningContent: reasoning.String()}
	for _, index := range indices {
		message.ToolCalls = append(message.ToolCalls, *toolCalls[index])
	}
	return &openAIChatResponse{Choices: []openAIChatChoice{{Message: message, FinishReason: finishReason}}}, nil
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
	TopP            float64                `json:"top_p,omitempty"`
	MaxTokens       int                    `json:"max_tokens"`
	Tools           []openAITool           `json:"tools,omitempty"`
	ToolChoice      string                 `json:"tool_choice,omitempty"`
	ResponseFormat  *openAIResponseFormat  `json:"response_format,omitempty"`
	Thinking        *openAIThinkingOptions `json:"thinking,omitempty"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
	Stream          bool                   `json:"stream"`
}

type openAIResponseFormat struct {
	Type string `json:"type"`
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

func toDeepSeekResponseFormat(format *dto.ResponseFormat) *openAIResponseFormat {
	if format == nil || format.Type == "" {
		return nil
	}
	return &openAIResponseFormat{Type: "json_object"}
}

type openAIThinkingOptions struct {
	Type string `json:"type"`
}

type openAIChatMessage struct {
	Role             string           `json:"role"`
	Content          string           `json:"content,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	ToolCallID       string           `json:"tool_call_id,omitempty"`
	Name             string           `json:"name,omitempty"`
	ToolCalls        []openAIToolCall `json:"tool_calls,omitempty"`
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
	Choices []openAIChatChoice `json:"choices"`
}

type openAIChatChoice struct {
	Message      openAIChatMessage `json:"message"`
	FinishReason string            `json:"finish_reason"`
}

type openAIChatStreamChunk struct {
	Choices []struct {
		Delta        openAIChatStreamDelta `json:"delta"`
		FinishReason string                `json:"finish_reason"`
	} `json:"choices"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

type openAIChatStreamDelta struct {
	Content          string                     `json:"content"`
	ReasoningContent string                     `json:"reasoning_content"`
	ToolCalls        []openAIChatStreamToolCall `json:"tool_calls"`
}

type openAIChatStreamToolCall struct {
	Index    int                `json:"index"`
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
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
			converted := openAIChatMessage{
				Role:             "assistant",
				Content:          message.Content,
				ReasoningContent: message.ReasoningContent,
			}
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
