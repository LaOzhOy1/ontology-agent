package service

import (
	"context"
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

// TestEndNodeSelectsAndRenamesOutputs verifies the end node pulls upstream
// variables by selector and renames them into the final output map.
func TestEndNodeSelectsAndRenamesOutputs(t *testing.T) {
	definition := &agentdsldto.AgentDefinition{
		ID: "end-outputs",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "make", Type: agentdsldto.NodeTypeCode, CodeConfig: &agentdsldto.CodeConfig{
				Language: "javascript",
				Code:     `function main() { return { greeting: "hi", noise: "x" }; }`,
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd, EndConfig: &agentdsldto.EndConfig{
				Outputs: []agentdsldto.EndOutput{
					{Name: "message", Selector: agentdsldto.Selector{"make", "greeting"}},
				},
			}},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "make"}, {From: "make", To: "end"}},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil)
	events, err := service.Run(context.Background(), definition.ID, workflowdto.RunRequest{Input: "go"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	end := findEvent(collectEvents(events), "end", observabilitymodel.EventStatusCompleted)
	if end == nil {
		t.Fatal("end node did not complete")
	}
	output, ok := end.Output.(map[string]any)
	if !ok || output["message"] != "hi" {
		t.Fatalf("end output = %#v, want message=hi", end.Output)
	}
	if _, leaked := output["noise"]; leaked {
		t.Fatalf("end output leaked unselected field: %#v", output)
	}
	if _, leaked := output["greeting"]; leaked {
		t.Fatalf("end output kept pre-rename name: %#v", output)
	}
}

// TestEndNodeWithoutOutputsPassesThrough keeps the legacy behavior for drafts
// authored before typed end outputs.
func TestEndNodeWithoutOutputsPassesThrough(t *testing.T) {
	definition := &agentdsldto.AgentDefinition{
		ID: "end-passthrough",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "end"}},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil)
	events, err := service.Run(context.Background(), definition.ID, workflowdto.RunRequest{Input: "passthrough"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	end := findEvent(collectEvents(events), "end", observabilitymodel.EventStatusCompleted)
	if end == nil || end.Output != "passthrough" {
		t.Fatalf("end output = %#v, want passthrough", end)
	}
}

// TestAggregatorMergesTakenBranch verifies that only the branch actually taken
// contributes a value to the aggregator's output.
func TestAggregatorMergesTakenBranch(t *testing.T) {
	definition := &agentdsldto.AgentDefinition{
		ID: "aggregate",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "route", Type: agentdsldto.NodeTypeIfElse, IfElseConfig: &agentdsldto.IfElseConfig{
				ElseCaseID: "else",
				Cases: []agentdsldto.ConditionCase{{
					ID: "hot", LogicalOperator: "and",
					Conditions: []agentdsldto.Condition{
						{Selector: agentdsldto.Selector{"sys", "input"}, Operator: "is", Value: "hot"},
					},
				}},
			}},
			{ID: "hot", Type: agentdsldto.NodeTypeCode, CodeConfig: constantCodeConfig("hot")},
			{ID: "cold", Type: agentdsldto.NodeTypeCode, CodeConfig: constantCodeConfig("cold")},
			{ID: "merge", Type: agentdsldto.NodeTypeAggregator, AggregatorConfig: &agentdsldto.AggregatorConfig{
				Variables: []agentdsldto.Selector{
					{"hot", "branch"},
					{"cold", "branch"},
				},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd, EndConfig: &agentdsldto.EndConfig{
				Outputs: []agentdsldto.EndOutput{
					{Name: "picked", Selector: agentdsldto.Selector{"merge", "output"}},
				},
			}},
		},
		Edges: []agentdsldto.Edge{
			{From: "trigger", To: "route"},
			{From: "route", To: "hot", SourceHandle: "hot"},
			{From: "route", To: "cold", SourceHandle: "else"},
			{From: "hot", To: "merge"},
			{From: "cold", To: "merge"},
			{From: "merge", To: "end"},
		},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil)
	events, err := service.Run(context.Background(), definition.ID, workflowdto.RunRequest{Input: "hot"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	collected := collectEvents(events)
	merge := findEvent(collected, "merge", observabilitymodel.EventStatusCompleted)
	if merge == nil {
		t.Fatal("aggregator did not complete")
	}
	output, ok := merge.Output.(map[string]any)
	if !ok || output["output"] != "hot" {
		t.Fatalf("aggregator output = %#v, want output=hot", merge.Output)
	}
	end := findEvent(collected, "end", observabilitymodel.EventStatusCompleted)
	if end == nil {
		t.Fatal("end did not complete")
	}
	endOutput, ok := end.Output.(map[string]any)
	if !ok || endOutput["picked"] != "hot" {
		t.Fatalf("end output = %#v, want picked=hot", end.Output)
	}
}
