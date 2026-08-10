package service

import (
	"context"
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

// fakeChatVarStore is an in-memory ChatVariableStore keyed by session id.
type fakeChatVarStore struct {
	data map[string]map[string]any
}

func newFakeChatVarStore() *fakeChatVarStore {
	return &fakeChatVarStore{data: map[string]map[string]any{}}
}

func (s *fakeChatVarStore) Load(_ context.Context, sessionID string) (map[string]any, error) {
	stored := s.data[sessionID]
	out := make(map[string]any, len(stored))
	for k, v := range stored {
		out[k] = v
	}
	return out, nil
}

func (s *fakeChatVarStore) Save(_ context.Context, sessionID string, values map[string]any) error {
	saved := make(map[string]any, len(values))
	for k, v := range values {
		saved[k] = v
	}
	s.data[sessionID] = saved
	return nil
}

// assignAndReadDefinition writes sys.input into a chat variable via an assigner,
// then a downstream code node reads it back through the chat namespace.
func assignAndReadDefinition() *agentdsldto.AgentDefinition {
	return &agentdsldto.AgentDefinition{
		ID:            "chat-flow",
		ChatVariables: []agentdsldto.ChatVariableDecl{{Name: "current_symbol", Type: "text"}},
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "remember", Type: agentdsldto.NodeTypeAssigner, AssignerConfig: &agentdsldto.AssignerConfig{
				Assignments: []agentdsldto.Assignment{
					{Variable: "current_symbol", Selector: agentdsldto.Selector{"sys", "input"}},
				},
			}},
			{ID: "echo", Type: agentdsldto.NodeTypeCode, CodeConfig: &agentdsldto.CodeConfig{
				Language: "javascript",
				Code:     `function main(inputs) { return { seen: inputs.symbol }; }`,
				Inputs: []agentdsldto.VariableBinding{
					{Name: "symbol", Selector: agentdsldto.Selector{"chat", "current_symbol"}},
				},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{
			{From: "trigger", To: "remember"},
			{From: "remember", To: "echo"},
			{From: "echo", To: "end"},
		},
	}
}

func TestAssignerWriteVisibleToDownstreamSameRun(t *testing.T) {
	store := newFakeChatVarStore()
	service := New(staticDSLReader{definition: assignAndReadDefinition()}, nil, nil).WithChatVariableStore(store)

	events, err := service.Run(context.Background(), "chat-flow", workflowdto.RunRequest{
		Input: "00700.HK", SessionID: "s1",
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	echo := findEvent(collectEvents(events), "echo", observabilitymodel.EventStatusCompleted)
	if echo == nil {
		t.Fatal("echo node did not complete")
	}
	output, ok := echo.Output.(map[string]any)
	if !ok || output["seen"] != "00700.HK" {
		t.Fatalf("downstream did not see assigned chat variable: %#v", echo.Output)
	}
	if store.data["s1"]["current_symbol"] != "00700.HK" {
		t.Fatalf("chat variable not persisted: %#v", store.data)
	}
}

func TestChatVariablesPersistAcrossRuns(t *testing.T) {
	store := newFakeChatVarStore()
	store.data["s1"] = map[string]any{"current_symbol": "AAPL"}

	// This definition only reads the chat variable; no assigner overwrites it.
	definition := &agentdsldto.AgentDefinition{
		ID:            "chat-read",
		ChatVariables: []agentdsldto.ChatVariableDecl{{Name: "current_symbol", Type: "text"}},
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "echo", Type: agentdsldto.NodeTypeCode, CodeConfig: &agentdsldto.CodeConfig{
				Language: "javascript",
				Code:     `function main(inputs) { return { seen: inputs.symbol }; }`,
				Inputs: []agentdsldto.VariableBinding{
					{Name: "symbol", Selector: agentdsldto.Selector{"chat", "current_symbol"}},
				},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "echo"}, {From: "echo", To: "end"}},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil).WithChatVariableStore(store)

	events, err := service.Run(context.Background(), "chat-read", workflowdto.RunRequest{
		Input: "ignored", SessionID: "s1",
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	echo := findEvent(collectEvents(events), "echo", observabilitymodel.EventStatusCompleted)
	if echo == nil {
		t.Fatal("echo node did not complete")
	}
	output, ok := echo.Output.(map[string]any)
	if !ok || output["seen"] != "AAPL" {
		t.Fatalf("prior-run chat variable not loaded: %#v", echo.Output)
	}
}

func TestChatVariableDefaultApplied(t *testing.T) {
	store := newFakeChatVarStore()
	definition := &agentdsldto.AgentDefinition{
		ID:            "chat-default",
		ChatVariables: []agentdsldto.ChatVariableDecl{{Name: "market", Type: "text", Default: "HK"}},
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "echo", Type: agentdsldto.NodeTypeCode, CodeConfig: &agentdsldto.CodeConfig{
				Language: "javascript",
				Code:     `function main(inputs) { return { seen: inputs.m }; }`,
				Inputs: []agentdsldto.VariableBinding{
					{Name: "m", Selector: agentdsldto.Selector{"chat", "market"}},
				},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "echo"}, {From: "echo", To: "end"}},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil).WithChatVariableStore(store)
	events, err := service.Run(context.Background(), "chat-default", workflowdto.RunRequest{
		Input: "x", SessionID: "s2",
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	echo := findEvent(collectEvents(events), "echo", observabilitymodel.EventStatusCompleted)
	if echo == nil {
		t.Fatal("echo node did not complete")
	}
	output, ok := echo.Output.(map[string]any)
	if !ok || output["seen"] != "HK" {
		t.Fatalf("chat variable default not applied: %#v", echo.Output)
	}
}
