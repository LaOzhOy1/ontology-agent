package service

import (
	"context"
	"testing"

	"ontofly/internal/agentdsl/model"
)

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
