package service

import (
	"context"
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	agentrundto "ontofly/internal/agentrun/dto"
	agentrunmodel "ontofly/internal/agentrun/model"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

func todoWorkflowDefinition(enableTodoList bool) *agentdsldto.AgentDefinition {
	definition := validWorkflowDefinition()
	definition.Nodes[1].AgentConfig.EnableTodoList = enableTodoList
	return definition
}

func runnerTodos() []agentrundto.TodoItem {
	return []agentrundto.TodoItem{
		{Title: "收集数据", Status: "done"},
		{Title: "汇总结论", Status: "in_progress"},
	}
}

func TestRunEmitsTodoUpdateEventsAndOutputTodos(t *testing.T) {
	dslReader := staticDSLReader{definition: todoWorkflowDefinition(true)}
	agentRunner := &recordingAgentRunner{responseText: "agent:hello", todos: runnerTodos()}
	sink := &recordingEventSink{}
	service := NewWithConfig(dslReader, agentRunner, nil, 4, sink)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)

	update := findEventType(collected, "todo_update")
	if update == nil {
		t.Fatalf("todo_update event missing: %#v", collected)
	}
	if update.NodeID != "agent" || update.Status != observabilitymodel.EventStatusStreaming {
		t.Fatalf("todo_update event = %#v", update)
	}
	if len(update.Todos) != 2 || update.Todos[0].Title != "收集数据" || update.Todos[1].Status != "in_progress" {
		t.Fatalf("todo_update todos = %#v", update.Todos)
	}
	for _, event := range sink.events {
		if event.Type == "todo_update" {
			t.Fatal("transient todo_update was written to the observability sink")
		}
	}

	completed := findEvent(collected, "agent", observabilitymodel.EventStatusCompleted)
	if completed == nil {
		t.Fatalf("agent completion missing: %#v", collected)
	}
	output, ok := completed.Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T, want map[string]any", completed.Output)
	}
	todos, ok := output["todos"].([]any)
	if !ok || len(todos) != 2 {
		t.Fatalf("output todos = %#v", output["todos"])
	}
	first, ok := todos[0].(map[string]any)
	if !ok || first["title"] != "收集数据" || first["status"] != "done" {
		t.Fatalf("output todos[0] = %#v", todos[0])
	}
}

func TestRunOmitsTodosWhenTodoListDisabled(t *testing.T) {
	dslReader := staticDSLReader{definition: todoWorkflowDefinition(false)}
	agentRunner := &recordingAgentRunner{responseText: "agent:hello", todos: runnerTodos()}
	service := New(dslReader, agentRunner, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)
	completed := findEvent(collected, "agent", observabilitymodel.EventStatusCompleted)
	if completed == nil {
		t.Fatalf("agent completion missing: %#v", collected)
	}
	output, ok := completed.Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T, want map[string]any", completed.Output)
	}
	if _, exists := output["todos"]; exists {
		t.Fatalf("output todos = %#v, want the field omitted", output["todos"])
	}
}

type recordingSnapshotStore struct {
	saved *agentrunmodel.RunSnapshot
}

func (s *recordingSnapshotStore) Save(_ context.Context, snapshot agentrunmodel.RunSnapshot) error {
	s.saved = &snapshot
	return nil
}

func (s *recordingSnapshotStore) Get(context.Context, string) (*agentrunmodel.RunSnapshot, error) {
	return s.saved, nil
}

func (s *recordingSnapshotStore) Delete(context.Context, string) error { return nil }

func TestSuspendSnapshotPersistsTodos(t *testing.T) {
	dslReader := staticDSLReader{definition: todoWorkflowDefinition(true)}
	agentRunner := &recordingAgentRunner{
		todos: runnerTodos(),
		suspension: &agentrundto.Suspension{
			Messages:    []agentrundto.Message{{Role: "user", Content: "hello"}},
			PendingTool: agentrundto.ToolCall{ID: "call-1", Name: "human_handoff"},
			HumanPrompt: "approve?",
			Todos:       runnerTodos(),
		},
	}
	store := &recordingSnapshotStore{}
	service := New(dslReader, agentRunner, nil).WithSnapshotStore(store)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	_ = collectEvents(events)

	if store.saved == nil {
		t.Fatal("snapshot was not saved")
	}
	if len(store.saved.Todos) != 2 || store.saved.Todos[0].Title != "收集数据" || store.saved.Todos[1].Status != "in_progress" {
		t.Fatalf("snapshot todos = %#v", store.saved.Todos)
	}
}

func TestResumeRestoresTodosAndEmitsTodoUpdates(t *testing.T) {
	dslReader := staticDSLReader{definition: todoWorkflowDefinition(true)}
	agentRunner := &recordingAgentRunner{responseText: "agent:resumed", todos: runnerTodos()}
	store := &staticSnapshotStore{snapshot: &agentrunmodel.RunSnapshot{
		RunID:          "run-todo-resume",
		AgentID:        "demo-agent",
		State:          agentrunmodel.RunStateWaitingHuman,
		SuspendedNode:  "agent",
		Input:          "question",
		CompletedNodes: []string{"trigger"},
		Outputs:        map[string]any{"trigger": "question"},
		Todos: []agentrunmodel.SnapshotTodoItem{
			{Title: "收集数据", Status: "done"},
			{Title: "汇总结论", Status: "in_progress"},
		},
	}}
	service := New(dslReader, agentRunner, nil).WithSnapshotStore(store)

	events, err := service.Resume(context.Background(), "run-todo-resume", workflowdto.ResumeRequest{HumanInput: "approved"})
	if err != nil {
		t.Fatalf("Resume returned error: %v", err)
	}
	collected := collectEvents(events)

	if len(agentRunner.lastResumeRequest.Todos) != 2 || agentRunner.lastResumeRequest.Todos[0].Status != "done" {
		t.Fatalf("resume request todos = %#v", agentRunner.lastResumeRequest.Todos)
	}
	update := findEventType(collected, "todo_update")
	if update == nil || update.NodeID != "agent" || len(update.Todos) != 2 {
		t.Fatalf("resumed todo_update event = %#v", update)
	}
	completed := findEvent(collected, "agent", observabilitymodel.EventStatusCompleted)
	if completed == nil {
		t.Fatalf("agent completion missing: %#v", collected)
	}
	output, ok := completed.Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T, want map[string]any", completed.Output)
	}
	if todos, ok := output["todos"].([]any); !ok || len(todos) != 2 {
		t.Fatalf("resumed output todos = %#v", output["todos"])
	}
}
