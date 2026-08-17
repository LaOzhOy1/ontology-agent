package service

import (
	"context"
	"strings"
	"testing"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/agentdsl/model"
)

func TestGetDefinitionValidatesLinearM1DSL(t *testing.T) {
	service := New(staticDefinitionRepo{definition: validDefinition()})

	definition, err := service.GetDefinition(context.Background(), "demo-agent")
	if err != nil {
		t.Fatalf("GetDefinition returned error: %v", err)
	}
	if definition.ID != "demo-agent" {
		t.Fatalf("definition id = %q, want demo-agent", definition.ID)
	}
	if len(definition.Nodes) != 3 {
		t.Fatalf("node count = %d, want 3", len(definition.Nodes))
	}
	if definition.Nodes[1].Type != dto.NodeTypeAgent {
		t.Fatalf("second node type = %q, want agent", definition.Nodes[1].Type)
	}
}

func TestGetDefinitionPreservesEditorViewportAndNodePositions(t *testing.T) {
	definition := validDefinition()
	definition.Viewport = &model.Viewport{X: -125, Y: 48, Zoom: 1.25}
	definition.Nodes[1].Position = &model.Position{X: 365, Y: 138}
	service := New(staticDefinitionRepo{definition: definition})

	result, err := service.GetDefinition(context.Background(), "demo-agent")
	if err != nil {
		t.Fatalf("GetDefinition returned error: %v", err)
	}
	if result.Viewport == nil || result.Viewport.X != -125 || result.Viewport.Y != 48 || result.Viewport.Zoom != 1.25 {
		t.Fatalf("viewport = %#v, want persisted editor viewport", result.Viewport)
	}
	if result.Nodes[1].Position == nil || result.Nodes[1].Position.X != 365 || result.Nodes[1].Position.Y != 138 {
		t.Fatalf("node position = %#v, want persisted workflow coordinates", result.Nodes[1].Position)
	}
}

func TestGetDefinitionAllowsHITLOnLinearSpine(t *testing.T) {
	definition := validDefinition()
	definition.Nodes[1].AgentConfig.HITL = true
	service := New(staticDefinitionRepo{definition: definition})

	if _, err := service.GetDefinition(context.Background(), "demo-agent"); err != nil {
		t.Fatalf("HITL on a linear agent node should be allowed, got: %v", err)
	}
}

func TestGetDefinitionAllowsHITLInsideExclusiveIfElseBranch(t *testing.T) {
	definition := &model.AgentDefinition{
		ID: "conditional-hitl",
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "route", Type: model.NodeTypeIfElse, IfElseConfig: &model.IfElseConfig{
				Cases:      []model.ConditionCase{{ID: "safe", Conditions: []model.Condition{{Selector: model.Selector{"sys", "input"}, Operator: "is", Value: "safe"}}}},
				ElseCaseID: "danger",
			}},
			{ID: "safe_agent", Type: model.NodeTypeAgent, AgentConfig: &model.AgentConfig{
				Provider: "anthropic", ModelID: "m", HITL: true,
			}},
			{ID: "danger_agent", Type: model.NodeTypeAgent, AgentConfig: &model.AgentConfig{
				Provider: "anthropic", ModelID: "m",
			}},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{
			{From: "trigger", To: "route"},
			{From: "route", To: "safe_agent", SourceHandle: "safe"},
			{From: "route", To: "danger_agent", SourceHandle: "danger"},
			{From: "safe_agent", To: "end"},
			{From: "danger_agent", To: "end"},
		},
	}
	service := New(staticDefinitionRepo{definition: definition})

	if _, err := service.GetDefinition(context.Background(), "conditional-hitl"); err != nil {
		t.Fatalf("HITL inside an exclusive If/Else branch should be allowed, got: %v", err)
	}
}

func TestGetDefinitionRejectsHITLInParallelBranch(t *testing.T) {
	// trigger -> {agent_a, agent_b} -> end; agent_a and agent_b run concurrently.
	definition := &model.AgentDefinition{
		ID: "parallel-agent",
		Execution: model.ExecutionConfig{
			FailureStrategy: model.FailureStrategyBestEffort,
		},
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "agent_a", Type: model.NodeTypeAgent, AgentConfig: &model.AgentConfig{
				Provider: "anthropic", ModelID: "m", HITL: true,
			}},
			{ID: "agent_b", Type: model.NodeTypeAgent, AgentConfig: &model.AgentConfig{
				Provider: "anthropic", ModelID: "m",
			}},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{
			{From: "trigger", To: "agent_a"},
			{From: "trigger", To: "agent_b"},
			{From: "agent_a", To: "end"},
			{From: "agent_b", To: "end"},
		},
	}
	service := New(staticDefinitionRepo{definition: definition})

	_, err := service.GetDefinition(context.Background(), "parallel-agent")
	if err == nil {
		t.Fatal("expected rejection of HITL inside a parallel branch")
	}
	if !strings.Contains(err.Error(), "parallel branches") {
		t.Fatalf("error = %q, want parallel branches rejection", err.Error())
	}
}

func TestGetDefinitionRejectsUnsupportedNodeType(t *testing.T) {
	definition := validDefinition()
	definition.Nodes[1].Type = model.NodeType("unknown")
	service := New(staticDefinitionRepo{definition: definition})

	_, err := service.GetDefinition(context.Background(), "demo-agent")
	if err == nil {
		t.Fatal("GetDefinition returned nil error")
	}
	if !strings.Contains(err.Error(), "unsupported node type") {
		t.Fatalf("error = %q, want unsupported node type", err.Error())
	}
}

func TestGetDefinitionRejectsInvalidAgentConfig(t *testing.T) {
	definition := validDefinition()
	definition.Nodes[1].AgentConfig.Provider = ""
	service := New(staticDefinitionRepo{definition: definition})

	_, err := service.GetDefinition(context.Background(), "demo-agent")
	if err == nil {
		t.Fatal("GetDefinition returned nil error")
	}
	if !strings.Contains(err.Error(), "provider is required") {
		t.Fatalf("error = %q, want provider is required", err.Error())
	}
}

func TestGetDefinitionRejectsIfElseStructuredOutputSelectorWithoutSchema(t *testing.T) {
	definition := &model.AgentDefinition{
		ID: "missing-structured-output",
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "safety", Type: model.NodeTypeAgent, AgentConfig: &model.AgentConfig{
				Provider: "anthropic", ModelID: "m", SystemPrompt: "check", Temperature: 0.2,
			}},
			{ID: "route", Type: model.NodeTypeIfElse, IfElseConfig: &model.IfElseConfig{
				Cases: []model.ConditionCase{{ID: "safe", Conditions: []model.Condition{{
					Selector: model.Selector{"safety", "structured_output", "risk_level"},
					Operator: "equals",
					Value:    "safe",
				}}}},
				ElseCaseID: "danger",
			}},
			{ID: "safe_end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{
			{From: "trigger", To: "safety"},
			{From: "safety", To: "route"},
			{From: "route", To: "safe_end", SourceHandle: "safe"},
			{From: "route", To: "safe_end", SourceHandle: "danger"},
		},
	}
	service := New(staticDefinitionRepo{definition: definition})

	_, err := service.GetDefinition(context.Background(), "missing-structured-output")
	if err == nil {
		t.Fatal("GetDefinition returned nil error")
	}
	if !strings.Contains(err.Error(), "has not enabled structured_output") {
		t.Fatalf("error = %q, want structured_output selector rejection", err.Error())
	}
}

func TestGetDefinitionAllowsDeepSeekAgentConfig(t *testing.T) {
	definition := validDefinition()
	definition.Nodes[1].AgentConfig.Provider = "deepseek"
	definition.Nodes[1].AgentConfig.ModelID = "deepseek-v4-flash"
	definition.Nodes[1].AgentConfig.Temperature = 1.5
	service := New(staticDefinitionRepo{definition: definition})

	if _, err := service.GetDefinition(context.Background(), "demo-agent"); err != nil {
		t.Fatalf("DeepSeek config should be valid, got: %v", err)
	}
}

func TestGetDefinitionAllowsOpenAIAgentConfig(t *testing.T) {
	definition := validDefinition()
	definition.Nodes[1].AgentConfig.Provider = "openai"
	definition.Nodes[1].AgentConfig.ModelID = "gpt-5.4"
	definition.Nodes[1].AgentConfig.Temperature = 1.5
	service := New(staticDefinitionRepo{definition: definition})

	if _, err := service.GetDefinition(context.Background(), "demo-agent"); err != nil {
		t.Fatalf("OpenAI config should be valid, got: %v", err)
	}
}

type staticDefinitionRepo struct {
	definition *model.AgentDefinition
}

func (r staticDefinitionRepo) GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	_ = ctx
	_ = agentID
	return r.definition, nil
}

func validDefinition() *model.AgentDefinition {
	return &model.AgentDefinition{
		ID: "demo-agent",
		Nodes: []model.Node{
			{
				ID:   "trigger",
				Type: model.NodeTypeTrigger,
			},
			{
				ID:   "agent",
				Type: model.NodeTypeAgent,
				AgentConfig: &model.AgentConfig{
					Provider:     "anthropic",
					ModelID:      "claude-3-5-sonnet-latest",
					SystemPrompt: "Answer directly.",
					Temperature:  0.2,
				},
			},
			{
				ID:   "end",
				Type: model.NodeTypeEnd,
			},
		},
		Edges: []model.Edge{
			{
				From: "trigger",
				To:   "agent",
			},
			{
				From: "agent",
				To:   "end",
			},
		},
	}
}
