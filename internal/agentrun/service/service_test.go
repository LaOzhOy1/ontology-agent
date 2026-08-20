package service

import (
	"context"
	"testing"
	"time"

	"ontofly/internal/agentrun/dto"
	sessiondto "ontofly/internal/session/dto"
	sessionmodel "ontofly/internal/session/model"
	skilldto "ontofly/internal/skill/dto"
)

func TestRunAgentReadsHistoryAndPersistsTurn(t *testing.T) {
	adapter := &recordingAdapter{responseText: "assistant answer"}
	memory := &recordingSessionMemory{
		messages: []sessiondto.Message{
			{
				ID:        1,
				SessionID: "session-a",
				Role:      sessionmodel.RoleUser,
				Content:   "first input",
				CreatedAt: time.Now().UTC(),
			},
			{
				ID:        2,
				SessionID: "session-a",
				Role:      sessionmodel.RoleAssistant,
				Content:   "first answer",
				CreatedAt: time.Now().UTC(),
			},
		},
	}
	service := New(adapter, memory)

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:     "run-a",
		NodeID:    "agent",
		SessionID: "session-a",
		Input:     "second input",
		Config: dto.AgentConfig{
			Provider:      "anthropic",
			ModelID:       "claude-3-5-sonnet-latest",
			MemoryEnabled: true,
		},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "assistant answer" {
		t.Fatalf("response text = %q, want assistant answer", response.Text)
	}
	if len(adapter.lastRequest.Messages) != 3 {
		t.Fatalf("message count = %d, want 3", len(adapter.lastRequest.Messages))
	}
	if adapter.lastRequest.Messages[0].Content != "first input" ||
		adapter.lastRequest.Messages[2].Content != "second input" {
		t.Fatalf("messages = %#v, want history plus current input", adapter.lastRequest.Messages)
	}
	if len(memory.appended) != 2 {
		t.Fatalf("append count = %d, want 2", len(memory.appended))
	}
	if memory.appended[0].Role != sessionmodel.RoleUser || memory.appended[1].Role != sessionmodel.RoleAssistant {
		t.Fatalf("appended roles = %#v, want user then assistant", memory.appended)
	}
}

func TestRunAgentSkipsMemoryUnlessEnabled(t *testing.T) {
	adapter := &recordingAdapter{responseText: "assistant answer"}
	memory := &recordingSessionMemory{
		messages: []sessiondto.Message{
			{
				ID:        1,
				SessionID: "session-a",
				Role:      sessionmodel.RoleUser,
				Content:   "first input",
				CreatedAt: time.Now().UTC(),
			},
		},
	}
	service := New(adapter, memory)

	// MemoryConfigured alone must not turn memory on: the runtime only reads
	// and writes session history when MemoryEnabled is explicitly true.
	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:     "run-a",
		NodeID:    "agent",
		SessionID: "session-a",
		Input:     "second input",
		Config: dto.AgentConfig{
			Provider:         "anthropic",
			ModelID:          "claude-3-5-sonnet-latest",
			MemoryConfigured: true,
		},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "assistant answer" {
		t.Fatalf("response text = %q, want assistant answer", response.Text)
	}
	if memory.listCalls != 0 {
		t.Fatalf("history reads = %d, want 0", memory.listCalls)
	}
	if len(adapter.lastRequest.Messages) != 1 || adapter.lastRequest.Messages[0].Content != "second input" {
		t.Fatalf("messages = %#v, want only the current input", adapter.lastRequest.Messages)
	}
	if len(memory.appended) != 0 {
		t.Fatalf("append count = %d, want 0", len(memory.appended))
	}
}

func TestRunAgentForwardsProviderTextDeltas(t *testing.T) {
	adapter := &recordingAdapter{responseText: "hello", deltas: []string{"hel", "lo"}}
	service := New(adapter, nil)
	received := []string{}

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "hi",
		Config:      dto.AgentConfig{Provider: "anthropic", ModelID: "test-model"},
		OnTextDelta: func(delta string) { received = append(received, delta) },
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "hello" || len(received) != 2 || received[0] != "hel" || received[1] != "lo" {
		t.Fatalf("response = %#v, deltas = %#v", response, received)
	}
}

func TestRunAgentDispatchesToolCalls(t *testing.T) {
	adapter := &toolLoopAdapter{}
	skills := &recordingSkillDispatcher{}
	service := New(adapter, nil, skills)

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:  "run-a",
		NodeID: "agent",
		Input:  "what time is it?",
		Config: dto.AgentConfig{
			Provider: "anthropic",
			ModelID:  "claude-3-5-sonnet-latest",
			SkillIDs: []string{"current_time"},
		},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "final answer" {
		t.Fatalf("response text = %q, want final answer", response.Text)
	}
	if skills.dispatchedName != "current_time" {
		t.Fatalf("dispatched skill = %q, want current_time", skills.dispatchedName)
	}
	if len(adapter.requests) != 2 {
		t.Fatalf("invoke count = %d, want 2", len(adapter.requests))
	}
	if len(adapter.requests[0].Tools) != 1 {
		t.Fatalf("tool count = %d, want 1", len(adapter.requests[0].Tools))
	}
	if adapter.requests[1].Messages[len(adapter.requests[1].Messages)-1].Role != "tool" {
		t.Fatalf("last role = %q, want tool", adapter.requests[1].Messages[len(adapter.requests[1].Messages)-1].Role)
	}
	if len(response.Invocations) != 3 {
		t.Fatalf("invocation count = %d, want 3", len(response.Invocations))
	}
	if response.Invocations[0].Kind != "llm" || response.Invocations[0].Round != 1 {
		t.Fatalf("first invocation = %#v, want round-one llm", response.Invocations[0])
	}
	if response.Invocations[1].Kind != "skill" || response.Invocations[1].Name != "current_time" {
		t.Fatalf("second invocation = %#v, want current_time skill", response.Invocations[1])
	}
	if response.Invocations[2].Kind != "llm" || response.Invocations[2].Output != "final answer" {
		t.Fatalf("third invocation = %#v, want final llm answer", response.Invocations[2])
	}
}

func TestRunAgentPreservesReasoningContentAcrossToolRounds(t *testing.T) {
	adapter := &reasoningToolLoopAdapter{}
	service := New(adapter, nil, &recordingSkillDispatcher{})

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-reasoning", NodeID: "agent", Input: "query",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "test-model", SkillIDs: []string{"inspect_ontology"}},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "final answer" || !adapter.sawReasoning {
		t.Fatalf("response = %#v, saw reasoning = %v", response, adapter.sawReasoning)
	}
}

func TestRunAgentResetsStreamedTextBetweenToolRounds(t *testing.T) {
	adapter := &toolLoopAdapter{streamText: true}
	service := New(adapter, nil, &recordingSkillDispatcher{})
	visible := ""
	resets := 0

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "what time is it?",
		Config: dto.AgentConfig{
			Provider: "anthropic", ModelID: "test-model", SkillIDs: []string{"current_time"},
		},
		OnTextDelta: func(delta string) { visible += delta },
		OnTextReset: func() {
			visible = ""
			resets++
		},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "final answer" || visible != "final answer" || resets != 1 {
		t.Fatalf("response = %#v, visible = %q, resets = %d", response, visible, resets)
	}
}

func TestRunAgentRoutesDeepSeekProvider(t *testing.T) {
	deepSeek := &recordingAdapter{responseText: "deepseek answer"}
	service := NewWithProvider("deepseek", deepSeek, nil)

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:  "run-deepseek",
		NodeID: "agent",
		Input:  "hello",
		Config: dto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-chat"},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "deepseek answer" || deepSeek.lastRequest.Config.Provider != "deepseek" {
		t.Fatalf("response=%#v request=%#v", response, deepSeek.lastRequest)
	}
}

func TestRunAgentRoutesOpenAIProvider(t *testing.T) {
	openAI := &recordingAdapter{responseText: "openai answer"}
	service := New(&recordingAdapter{responseText: "anthropic answer"}, nil).WithAdapter("openai", openAI)

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:  "run-openai",
		NodeID: "agent",
		Input:  "hello",
		Config: dto.AgentConfig{Provider: "openai", ModelID: "gpt-5.4"},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "openai answer" || openAI.lastRequest.Config.Provider != "openai" {
		t.Fatalf("response=%#v request=%#v", response, openAI.lastRequest)
	}
}

type recordingAdapter struct {
	responseText string
	lastRequest  dto.InvokeRequest
	deltas       []string
}

func (a *recordingAdapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	_ = ctx
	a.lastRequest = request
	for _, delta := range a.deltas {
		if request.OnTextDelta != nil {
			request.OnTextDelta(delta)
		}
	}
	return &dto.RunAgentResponse{Text: a.responseText}, nil
}

type toolLoopAdapter struct {
	requests   []dto.InvokeRequest
	streamText bool
}

type reasoningToolLoopAdapter struct {
	requests     int
	sawReasoning bool
}

func (a *reasoningToolLoopAdapter) Invoke(_ context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	a.requests++
	if a.requests == 1 {
		return &dto.RunAgentResponse{
			Think: "inspect first",
			ToolCalls: []dto.ToolCall{{
				ID: "call-1", Name: "inspect_ontology", Arguments: map[string]any{"question": "query"},
			}},
		}, nil
	}
	for _, message := range request.Messages {
		if message.Role == "assistant" && message.ToolCallID == "call-1" && message.ReasoningContent == "inspect first" {
			a.sawReasoning = true
		}
	}
	return &dto.RunAgentResponse{Text: "final answer"}, nil
}

func (a *toolLoopAdapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	_ = ctx
	a.requests = append(a.requests, request)
	if len(a.requests) == 1 {
		if a.streamText && request.OnTextDelta != nil {
			request.OnTextDelta("checking tool")
		}
		return &dto.RunAgentResponse{
			ToolCalls: []dto.ToolCall{
				{
					Name:      "current_time",
					Arguments: map[string]any{},
				},
			},
		}, nil
	}
	if a.streamText && request.OnTextDelta != nil {
		request.OnTextDelta("final answer")
	}
	return &dto.RunAgentResponse{Text: "final answer"}, nil
}

type recordingSkillDispatcher struct {
	dispatchedName string
}

func (d *recordingSkillDispatcher) ListAllowed(
	ctx context.Context,
	allowedSkillIDs []string,
) ([]skilldto.Skill, error) {
	_ = ctx
	result := make([]skilldto.Skill, 0, len(allowedSkillIDs))
	for _, name := range allowedSkillIDs {
		result = append(result, skilldto.Skill{
			Name:        name,
			Description: "test skill",
			Parameters:  map[string]any{"type": "object"},
		})
	}
	return result, nil
}

func (d *recordingSkillDispatcher) Dispatch(
	ctx context.Context,
	request skilldto.DispatchRequest,
) (*skilldto.DispatchResponse, error) {
	_ = ctx
	d.dispatchedName = request.Name
	return &skilldto.DispatchResponse{Content: "tool result"}, nil
}

type recordingSessionMemory struct {
	messages  []sessiondto.Message
	appended  []sessiondto.AppendMessageRequest
	listCalls int
}

func (m *recordingSessionMemory) ListMessages(ctx context.Context, sessionID string) ([]sessiondto.Message, error) {
	_ = ctx
	_ = sessionID
	m.listCalls++
	return m.messages, nil
}

func (m *recordingSessionMemory) AppendMessage(
	ctx context.Context,
	request sessiondto.AppendMessageRequest,
) (*sessiondto.Message, error) {
	_ = ctx
	m.appended = append(m.appended, request)
	return &sessiondto.Message{
		ID:        int64(len(m.appended)),
		SessionID: request.SessionID,
		Role:      request.Role,
		Content:   request.Content,
		CreatedAt: time.Now().UTC(),
	}, nil
}
