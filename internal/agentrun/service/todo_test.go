package service

import (
	"context"
	"strings"
	"testing"

	"ontofly/internal/agentrun/dto"
)

// todoLoopAdapter asks for todo_write on the first round, then answers.
type todoLoopAdapter struct {
	requests  []dto.InvokeRequest
	arguments map[string]any
}

func (a *todoLoopAdapter) Invoke(_ context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	a.requests = append(a.requests, request)
	if len(a.requests) == 1 {
		return &dto.RunAgentResponse{
			ToolCalls: []dto.ToolCall{{ID: "call-todo", Name: "todo_write", Arguments: a.arguments}},
		}, nil
	}
	return &dto.RunAgentResponse{Text: "final answer"}, nil
}

func validTodoArguments() map[string]any {
	return map[string]any{"todos": []any{
		map[string]any{"title": "收集数据", "status": "in_progress"},
		map[string]any{"title": "汇总结论", "status": "pending"},
	}}
}

func TestRunAgentExposesTodoWriteToolWhenEnabled(t *testing.T) {
	adapter := &recordingAdapter{responseText: "ok"}
	service := New(adapter, nil)

	_, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "hi",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "m", EnableTodoList: true},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if len(adapter.lastRequest.Tools) != 1 || adapter.lastRequest.Tools[0].Name != "todo_write" {
		t.Fatalf("tools = %#v, want the built-in todo_write tool", adapter.lastRequest.Tools)
	}
	if !strings.Contains(adapter.lastRequest.Config.SystemPrompt, "todo_write") {
		t.Fatalf("system prompt = %q, want todo_write guidance", adapter.lastRequest.Config.SystemPrompt)
	}
}

func TestRunAgentWithoutTodoListExposesNoTools(t *testing.T) {
	adapter := &recordingAdapter{responseText: "ok"}
	service := New(adapter, nil)

	_, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "hi",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "m"},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if len(adapter.lastRequest.Tools) != 0 {
		t.Fatalf("tools = %#v, want none", adapter.lastRequest.Tools)
	}
	if strings.Contains(adapter.lastRequest.Config.SystemPrompt, "todo_write") {
		t.Fatalf("system prompt = %q, want no todo guidance", adapter.lastRequest.Config.SystemPrompt)
	}
}

func TestRunAgentHandlesTodoWriteCall(t *testing.T) {
	adapter := &todoLoopAdapter{arguments: validTodoArguments()}
	service := New(adapter, nil)
	var snapshots [][]dto.TodoItem

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "plan and answer",
		Config:       dto.AgentConfig{Provider: "anthropic", ModelID: "m", EnableTodoList: true},
		OnTodoUpdate: func(todos []dto.TodoItem) { snapshots = append(snapshots, todos) },
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "final answer" {
		t.Fatalf("response text = %q, want final answer", response.Text)
	}
	if len(snapshots) != 1 || len(snapshots[0]) != 2 ||
		snapshots[0][0] != (dto.TodoItem{Title: "收集数据", Status: "in_progress"}) ||
		snapshots[0][1] != (dto.TodoItem{Title: "汇总结论", Status: "pending"}) {
		t.Fatalf("todo snapshots = %#v", snapshots)
	}
	if len(response.Todos) != 2 || response.Todos[0].Status != "in_progress" {
		t.Fatalf("response todos = %#v", response.Todos)
	}
	if len(adapter.requests) != 2 {
		t.Fatalf("invoke count = %d, want 2", len(adapter.requests))
	}
	last := adapter.requests[1].Messages[len(adapter.requests[1].Messages)-1]
	if last.Role != "tool" || last.ToolName != "todo_write" || last.Content != `{"ok":true,"count":2}` {
		t.Fatalf("todo_write tool message = %#v", last)
	}
}

func TestRunAgentRejectsInvalidTodoStatus(t *testing.T) {
	adapter := &todoLoopAdapter{arguments: map[string]any{"todos": []any{
		map[string]any{"title": "收集数据", "status": "doing"},
	}}}
	service := New(adapter, nil)
	callbacks := 0

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "plan and answer",
		Config:       dto.AgentConfig{Provider: "anthropic", ModelID: "m", EnableTodoList: true},
		OnTodoUpdate: func(todos []dto.TodoItem) { callbacks++ },
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if callbacks != 0 {
		t.Fatalf("todo update callbacks = %d, want 0", callbacks)
	}
	if response.Todos != nil {
		t.Fatalf("response todos = %#v, want nil", response.Todos)
	}
	last := adapter.requests[1].Messages[len(adapter.requests[1].Messages)-1]
	if last.Role != "tool" || !strings.Contains(last.Content, `"error":true`) || !strings.Contains(last.Content, "doing") {
		t.Fatalf("rejection tool message = %#v", last)
	}
}

func TestResponseFormatSurvivesBuiltInTodoWriteTool(t *testing.T) {
	format := &dto.ResponseFormat{
		Type:       "json_schema",
		JSONSchema: &dto.JSONSchemaFormatSpec{Name: "answer", Strict: true, Schema: map[string]any{"type": "object"}},
	}

	t.Run("todo list keeps structured output", func(t *testing.T) {
		adapter := &recordingAdapter{responseText: `{"answer":"ok"}`}
		service := New(adapter, nil)
		_, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
			RunID: "run-a", NodeID: "agent", Input: "hi",
			Config:         dto.AgentConfig{Provider: "anthropic", ModelID: "m", EnableTodoList: true},
			ResponseFormat: format,
		})
		if err != nil {
			t.Fatalf("RunAgent returned error: %v", err)
		}
		if adapter.lastRequest.ResponseFormat == nil {
			t.Fatal("response format was dropped even though only the built-in todo_write tool is bound")
		}
	})

	t.Run("skill binding still disables structured output", func(t *testing.T) {
		adapter := &recordingAdapter{responseText: "ok"}
		service := New(adapter, nil, &recordingSkillDispatcher{})
		_, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
			RunID: "run-a", NodeID: "agent", Input: "hi",
			Config: dto.AgentConfig{
				Provider: "anthropic", ModelID: "m",
				SkillIDs: []string{"current_time"}, EnableTodoList: true,
			},
			ResponseFormat: format,
		})
		if err != nil {
			t.Fatalf("RunAgent returned error: %v", err)
		}
		if adapter.lastRequest.ResponseFormat != nil {
			t.Fatal("response format should stay disabled when real tool bindings exist")
		}
	})
}

// todoHitlAdapter writes todos on round one, asks for human input on round
// two, and answers once the human tool result arrives.
type todoHitlAdapter struct {
	invocations int
}

func (a *todoHitlAdapter) Invoke(_ context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	a.invocations++
	last := request.Messages[len(request.Messages)-1]
	if last.Role == "tool" && last.ToolName == "human_handoff" {
		return &dto.RunAgentResponse{Text: "done after human"}, nil
	}
	if last.Role == "tool" && last.ToolName == "todo_write" {
		return &dto.RunAgentResponse{
			ToolCalls: []dto.ToolCall{{ID: "call-human", Name: "human_handoff", Arguments: map[string]any{"prompt": "approve?"}}},
		}, nil
	}
	return &dto.RunAgentResponse{
		ToolCalls: []dto.ToolCall{{ID: "call-todo", Name: "todo_write", Arguments: validTodoArguments()}},
	}, nil
}

func TestRunAgentSuspensionCarriesTodoSnapshot(t *testing.T) {
	service := New(&todoHitlAdapter{}, nil, &hitlDispatcher{})

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "please approve",
		Config: dto.AgentConfig{
			Provider: "anthropic", ModelID: "m",
			SkillIDs: []string{"human_handoff"}, HITL: true, EnableTodoList: true,
		},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if !response.Suspended || response.Suspension == nil {
		t.Fatalf("expected suspension, got %#v", response)
	}
	if len(response.Suspension.Todos) != 2 || response.Suspension.Todos[0].Title != "收集数据" {
		t.Fatalf("suspension todos = %#v", response.Suspension.Todos)
	}
}

func TestResumeAgentRestoresTodoSnapshot(t *testing.T) {
	adapter := &todoHitlAdapter{}
	service := New(adapter, nil, &hitlDispatcher{})
	config := dto.AgentConfig{
		Provider: "anthropic", ModelID: "m",
		SkillIDs: []string{"human_handoff"}, HITL: true, EnableTodoList: true,
	}

	suspended, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "please approve", Config: config,
	})
	if err != nil || !suspended.Suspended {
		t.Fatalf("expected suspension: resp=%#v err=%v", suspended, err)
	}

	resumed, err := service.ResumeAgent(context.Background(), dto.ResumeAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "please approve", HumanInput: "approved",
		Config:      config,
		Messages:    suspended.Suspension.Messages,
		PendingTool: suspended.Suspension.PendingTool,
		Todos:       suspended.Suspension.Todos,
	})
	if err != nil {
		t.Fatalf("ResumeAgent returned error: %v", err)
	}
	if resumed.Suspended {
		t.Fatalf("resume should not suspend again: %#v", resumed)
	}
	if len(resumed.Todos) != 2 || resumed.Todos[1].Status != "pending" {
		t.Fatalf("resumed todos = %#v, want the restored snapshot", resumed.Todos)
	}
}
