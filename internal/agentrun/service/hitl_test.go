package service

import (
	"context"
	"testing"

	"ontofly/internal/agentrun/dto"
	skilldto "ontofly/internal/skill/dto"
)

// hitlAdapter asks for the human_handoff tool on the first round, then answers.
type hitlAdapter struct {
	invokeCount int
}

func (a *hitlAdapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	_ = ctx
	a.invokeCount++
	// After the human result is folded in as a tool turn, return final text.
	last := request.Messages[len(request.Messages)-1]
	if last.Role == "tool" {
		return &dto.RunAgentResponse{Text: "done after human said: " + last.Content}, nil
	}
	return &dto.RunAgentResponse{
		ToolCalls: []dto.ToolCall{{ID: "call-1", Name: "human_handoff", Arguments: map[string]any{"prompt": "approve?"}}},
	}, nil
}

// hitlDispatcher returns a NeedsHuman result for human_handoff.
type hitlDispatcher struct{}

func (d *hitlDispatcher) ListAllowed(ctx context.Context, ids []string) ([]skilldto.Skill, error) {
	_ = ctx
	skills := make([]skilldto.Skill, 0, len(ids))
	for _, id := range ids {
		skills = append(skills, skilldto.Skill{Name: id, Description: "s", Parameters: map[string]any{"type": "object"}})
	}
	return skills, nil
}

func (d *hitlDispatcher) Dispatch(ctx context.Context, request skilldto.DispatchRequest) (*skilldto.DispatchResponse, error) {
	_ = ctx
	if request.Name == "human_handoff" {
		return &skilldto.DispatchResponse{NeedsHuman: true, HumanPrompt: "approve?"}, nil
	}
	return &skilldto.DispatchResponse{Content: "ok"}, nil
}

func TestRunAgentSuspendsOnHumanHandoff(t *testing.T) {
	service := New(&hitlAdapter{}, nil, &hitlDispatcher{})

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:  "run-a",
		NodeID: "agent",
		Input:  "please approve the delete",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "m", SkillIDs: []string{"human_handoff"}, HITL: true},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if !response.Suspended || response.Suspension == nil {
		t.Fatalf("expected suspension, got %#v", response)
	}
	if response.Suspension.PendingTool.Name != "human_handoff" {
		t.Fatalf("pending tool = %q, want human_handoff", response.Suspension.PendingTool.Name)
	}
	if response.Suspension.HumanPrompt != "approve?" {
		t.Fatalf("human prompt = %q, want approve?", response.Suspension.HumanPrompt)
	}
}

func TestHITLExposesBuiltInHumanHandoff(t *testing.T) {
	service := New(&hitlAdapter{}, nil)

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:  "run-built-in",
		NodeID: "agent",
		Input:  "please approve",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "m", HITL: true},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if !response.Suspended || response.Suspension == nil {
		t.Fatalf("expected built-in handoff suspension, got %#v", response)
	}
	if response.Suspension.HumanPrompt != "approve?" {
		t.Fatalf("human prompt = %q", response.Suspension.HumanPrompt)
	}

	resumed, err := service.ResumeAgent(context.Background(), dto.ResumeAgentRequest{
		RunID:       "run-built-in",
		NodeID:      "agent",
		Input:       "please approve",
		HumanInput:  "approved",
		Config:      dto.AgentConfig{Provider: "anthropic", ModelID: "m", HITL: true},
		Messages:    response.Suspension.Messages,
		PendingTool: response.Suspension.PendingTool,
	})
	if err != nil {
		t.Fatalf("ResumeAgent returned error: %v", err)
	}
	if resumed.Text != "done after human said: approved" {
		t.Fatalf("resumed text = %q", resumed.Text)
	}
}

func TestResumeAgentContinuesFromSnapshot(t *testing.T) {
	adapter := &hitlAdapter{}
	service := New(adapter, nil, &hitlDispatcher{})

	// First suspend.
	suspended, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID:  "run-a",
		NodeID: "agent",
		Input:  "please approve",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "m", SkillIDs: []string{"human_handoff"}, HITL: true},
	})
	if err != nil || !suspended.Suspended {
		t.Fatalf("expected suspension: resp=%#v err=%v", suspended, err)
	}

	// Then resume with human input.
	resumed, err := service.ResumeAgent(context.Background(), dto.ResumeAgentRequest{
		RunID:       "run-a",
		NodeID:      "agent",
		Input:       "please approve",
		HumanInput:  "approved",
		Config:      dto.AgentConfig{Provider: "anthropic", ModelID: "m", SkillIDs: []string{"human_handoff"}},
		Messages:    suspended.Suspension.Messages,
		PendingTool: suspended.Suspension.PendingTool,
	})
	if err != nil {
		t.Fatalf("ResumeAgent returned error: %v", err)
	}
	if resumed.Suspended {
		t.Fatalf("resume should not suspend again: %#v", resumed)
	}
	if resumed.Text != "done after human said: approved" {
		t.Fatalf("resumed text = %q, want folded human input", resumed.Text)
	}
}
