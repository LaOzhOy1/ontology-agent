package service

import (
	"context"
	"testing"

	"ontofly/internal/agentdsl/model"
)

func TestDefinitionValidatesAggregatorAndEndOutputs(t *testing.T) {
	base := func() *model.AgentDefinition {
		return &model.AgentDefinition{
			ID: "aggregate",
			Nodes: []model.Node{
				{ID: "trigger", Type: model.NodeTypeTrigger},
				{ID: "work", Type: model.NodeTypeCode, CodeConfig: validModelCode()},
				{ID: "merge", Type: model.NodeTypeAggregator, AggregatorConfig: &model.AggregatorConfig{
					Variables: []model.Selector{{"work", "result"}},
				}},
				{ID: "end", Type: model.NodeTypeEnd, EndConfig: &model.EndConfig{
					Outputs: []model.EndOutput{{Name: "final", Selector: model.Selector{"merge", "output"}}},
				}},
			},
			Edges: []model.Edge{
				{From: "trigger", To: "work"}, {From: "work", To: "merge"}, {From: "merge", To: "end"},
			},
		}
	}

	if _, err := New(staticDefinitionRepo{definition: base()}).GetDefinition(context.Background(), "aggregate"); err != nil {
		t.Fatalf("valid aggregator/end definition rejected: %v", err)
	}

	emptyAggregator := base()
	emptyAggregator.Nodes[2].AggregatorConfig.Variables = nil
	if _, err := New(staticDefinitionRepo{definition: emptyAggregator}).GetDefinition(context.Background(), "aggregate"); err == nil {
		t.Fatal("empty aggregator variables accepted, want error")
	}

	dupEnd := base()
	dupEnd.Nodes[3].EndConfig.Outputs = []model.EndOutput{
		{Name: "final", Selector: model.Selector{"merge", "output"}},
		{Name: "final", Selector: model.Selector{"work", "result"}},
	}
	if _, err := New(staticDefinitionRepo{definition: dupEnd}).GetDefinition(context.Background(), "aggregate"); err == nil {
		t.Fatal("duplicate end output name accepted, want error")
	}

	shortSelector := base()
	shortSelector.Nodes[3].EndConfig.Outputs = []model.EndOutput{{Name: "final", Selector: model.Selector{"merge"}}}
	if _, err := New(staticDefinitionRepo{definition: shortSelector}).GetDefinition(context.Background(), "aggregate"); err == nil {
		t.Fatal("single-part end selector accepted, want error")
	}
}

func TestDefinitionValidatesParameterExtractor(t *testing.T) {
	base := func() *model.AgentDefinition {
		return &model.AgentDefinition{
			ID: "extract",
			Nodes: []model.Node{
				{ID: "trigger", Type: model.NodeTypeTrigger},
				{ID: "extract", Type: model.NodeTypeParamExtr, ParamExtrConfig: &model.ParameterExtractConfig{
					Provider: "anthropic", ModelID: "claude-3-5-sonnet-latest",
					Instruction: "Extract fields.",
					Parameters:  []model.ExtractorParameter{{Name: "symbol", Type: "string", Required: true}},
				}},
				{ID: "end", Type: model.NodeTypeEnd},
			},
			Edges: []model.Edge{{From: "trigger", To: "extract"}, {From: "extract", To: "end"}},
		}
	}

	if _, err := New(staticDefinitionRepo{definition: base()}).GetDefinition(context.Background(), "extract"); err != nil {
		t.Fatalf("valid extractor rejected: %v", err)
	}

	noParams := base()
	noParams.Nodes[1].ParamExtrConfig.Parameters = nil
	if _, err := New(staticDefinitionRepo{definition: noParams}).GetDefinition(context.Background(), "extract"); err == nil {
		t.Fatal("extractor without parameters accepted, want error")
	}

	noInstruction := base()
	noInstruction.Nodes[1].ParamExtrConfig.Instruction = "  "
	if _, err := New(staticDefinitionRepo{definition: noInstruction}).GetDefinition(context.Background(), "extract"); err == nil {
		t.Fatal("extractor without instruction accepted, want error")
	}

	badName := base()
	badName.Nodes[1].ParamExtrConfig.Parameters[0].Name = "1bad"
	if _, err := New(staticDefinitionRepo{definition: badName}).GetDefinition(context.Background(), "extract"); err == nil {
		t.Fatal("extractor with leading-digit parameter name accepted, want error")
	}

	badType := base()
	badType.Nodes[1].ParamExtrConfig.Parameters[0].Type = "date"
	if _, err := New(staticDefinitionRepo{definition: badType}).GetDefinition(context.Background(), "extract"); err == nil {
		t.Fatal("extractor with unsupported parameter type accepted, want error")
	}
}

func TestDefinitionValidatesToolNode(t *testing.T) {
	definition := &model.AgentDefinition{
		ID: "tool",
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "tool", Type: model.NodeTypeTool, ToolConfig: &model.ToolConfig{
				SkillID: "input_safety", ToolName: "check_input_safety",
				Inputs: []model.VariableBinding{{Name: "input", Selector: model.Selector{"sys", "input"}}},
			}},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{{From: "trigger", To: "tool"}, {From: "tool", To: "end"}},
	}
	if _, err := New(staticDefinitionRepo{definition: definition}).GetDefinition(context.Background(), "tool"); err != nil {
		t.Fatalf("valid tool rejected: %v", err)
	}
	definition.Nodes[1].ToolConfig.ToolName = ""
	if _, err := New(staticDefinitionRepo{definition: definition}).GetDefinition(context.Background(), "tool"); err == nil {
		t.Fatal("tool without tool_name accepted")
	}
}

func TestDefinitionValidatesAssignerAgainstChatVariables(t *testing.T) {
	base := func() *model.AgentDefinition {
		return &model.AgentDefinition{
			ID:            "assign",
			ChatVariables: []model.ChatVariableDecl{{Name: "current_symbol", Type: "text"}},
			Nodes: []model.Node{
				{ID: "trigger", Type: model.NodeTypeTrigger},
				{ID: "remember", Type: model.NodeTypeAssigner, AssignerConfig: &model.AssignerConfig{
					Assignments: []model.Assignment{
						{Variable: "current_symbol", Selector: model.Selector{"sys", "input"}},
					},
				}},
				{ID: "end", Type: model.NodeTypeEnd},
			},
			Edges: []model.Edge{{From: "trigger", To: "remember"}, {From: "remember", To: "end"}},
		}
	}

	if _, err := New(staticDefinitionRepo{definition: base()}).GetDefinition(context.Background(), "assign"); err != nil {
		t.Fatalf("valid assigner definition rejected: %v", err)
	}

	undeclared := base()
	undeclared.Nodes[1].AssignerConfig.Assignments[0].Variable = "not_declared"
	if _, err := New(staticDefinitionRepo{definition: undeclared}).GetDefinition(context.Background(), "assign"); err == nil {
		t.Fatal("assigner writing an undeclared chat variable accepted, want error")
	}

	dupDecl := base()
	dupDecl.ChatVariables = append(dupDecl.ChatVariables, model.ChatVariableDecl{Name: "current_symbol"})
	if _, err := New(staticDefinitionRepo{definition: dupDecl}).GetDefinition(context.Background(), "assign"); err == nil {
		t.Fatal("duplicate chat variable declaration accepted, want error")
	}
}

func TestDefinitionValidatesCodeAndIfElseNodes(t *testing.T) {
	definition := &model.AgentDefinition{
		ID: "control-nodes",
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "prepare", Type: model.NodeTypeCode, CodeConfig: &model.CodeConfig{
				Language: "javascript", Code: `function main(inputs) { return inputs; }`, TimeoutMS: 5000,
			}},
			{ID: "route", Type: model.NodeTypeIfElse, IfElseConfig: &model.IfElseConfig{
				Cases: []model.ConditionCase{{
					ID: "yes", LogicalOperator: "and",
					Conditions: []model.Condition{{Selector: model.Selector{"prepare", "ok"}, Operator: "is", Value: true}},
				}},
				ElseCaseID: "else",
			}},
			{ID: "yes", Type: model.NodeTypeCode, CodeConfig: validModelCode()},
			{ID: "no", Type: model.NodeTypeCode, CodeConfig: validModelCode()},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{
			{From: "trigger", To: "prepare"}, {From: "prepare", To: "route"},
			{From: "route", To: "yes", SourceHandle: "yes"},
			{From: "route", To: "no", SourceHandle: "else"},
			{From: "yes", To: "end"}, {From: "no", To: "end"},
		},
	}
	service := New(staticDefinitionRepo{definition: definition})
	if _, err := service.GetDefinition(context.Background(), definition.ID); err != nil {
		t.Fatalf("GetDefinition() error = %v", err)
	}
}

func TestDefinitionRejectsRemovedForNode(t *testing.T) {
	definition := &model.AgentDefinition{
		ID: "iteration",
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "each", Type: model.NodeTypeFor, ForConfig: &model.ForConfig{
				IteratorSelector: model.Selector{"sys", "input", "items"},
				OutputSelector:   model.Selector{"transform", "result"},
				Body: model.Subgraph{
					Nodes: []model.Node{
						{ID: "body_start", Type: model.NodeTypeTrigger},
						{ID: "transform", Type: model.NodeTypeCode, CodeConfig: validModelCode()},
						{ID: "body_end", Type: model.NodeTypeEnd},
					},
					Edges: []model.Edge{{From: "body_start", To: "transform"}, {From: "transform", To: "body_end"}},
				},
			}},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{{From: "trigger", To: "each"}, {From: "each", To: "end"}},
	}
	service := New(staticDefinitionRepo{definition: definition})
	if _, err := service.GetDefinition(context.Background(), definition.ID); err == nil {
		t.Fatal("GetDefinition() error = nil, want unsupported For node")
	}
}

func TestDefinitionAllowsBoundedIfElseLoop(t *testing.T) {
	definition := &model.AgentDefinition{
		ID: "bounded-loop",
		Nodes: []model.Node{
			{ID: "trigger", Type: model.NodeTypeTrigger},
			{ID: "work", Type: model.NodeTypeCode, CodeConfig: validModelCode()},
			{ID: "route", Type: model.NodeTypeIfElse, IfElseConfig: &model.IfElseConfig{
				Cases:      []model.ConditionCase{{ID: "again", Conditions: []model.Condition{{Selector: model.Selector{"sys", "input"}, Operator: "not empty"}}}},
				ElseCaseID: "done",
				Loop:       model.LoopConfig{Enabled: true, ContinueCaseID: "again", MaxIterations: 3},
			}},
			{ID: "end", Type: model.NodeTypeEnd},
		},
		Edges: []model.Edge{
			{From: "trigger", To: "work"}, {From: "work", To: "route"},
			{From: "route", To: "work", SourceHandle: "again"}, {From: "route", To: "end", SourceHandle: "done"},
		},
	}
	if _, err := New(staticDefinitionRepo{definition: definition}).GetDefinition(context.Background(), definition.ID); err != nil {
		t.Fatalf("GetDefinition() error = %v", err)
	}
}

func validModelCode() *model.CodeConfig {
	return &model.CodeConfig{Language: "javascript", Code: `function main() { return { ok: true }; }`, TimeoutMS: 5000}
}
