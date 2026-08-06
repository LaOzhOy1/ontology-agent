package service

import (
	"context"
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

func TestCodeAndIfElseRouteOnlySelectedBranch(t *testing.T) {
	definition := &agentdsldto.AgentDefinition{
		ID: "conditional-code",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "score", Type: agentdsldto.NodeTypeCode, CodeConfig: &agentdsldto.CodeConfig{
				Language: "javascript",
				Code:     `function main(inputs) { return { score: inputs.score, tags: ["vip"] }; }`,
				Inputs: []agentdsldto.VariableBinding{
					{Name: "score", Selector: agentdsldto.Selector{"sys", "input", "score"}},
				},
			}},
			{ID: "route", Type: agentdsldto.NodeTypeIfElse, IfElseConfig: &agentdsldto.IfElseConfig{
				ElseCaseID: "else",
				Cases: []agentdsldto.ConditionCase{{
					ID: "qualified", LogicalOperator: "and",
					Conditions: []agentdsldto.Condition{
						{Selector: agentdsldto.Selector{"score", "score"}, Operator: ">=", Value: 80},
						{Selector: agentdsldto.Selector{"score", "tags"}, Operator: "contains", Value: "vip"},
					},
				}},
			}},
			{ID: "qualified", Type: agentdsldto.NodeTypeCode, CodeConfig: constantCodeConfig("qualified")},
			{ID: "rejected", Type: agentdsldto.NodeTypeCode, CodeConfig: constantCodeConfig("rejected")},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{
			{From: "trigger", To: "score"},
			{From: "score", To: "route"},
			{From: "route", To: "qualified", SourceHandle: "qualified"},
			{From: "route", To: "rejected", SourceHandle: "else"},
			{From: "qualified", To: "end"},
			{From: "rejected", To: "end"},
		},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil)
	events, err := service.Run(context.Background(), definition.ID, workflowdto.RunRequest{
		Input: map[string]any{"score": 88},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	collected := collectEvents(events)
	if findEvent(collected, "rejected", observabilitymodel.EventStatusCompleted) != nil {
		t.Fatal("unselected else branch executed")
	}
	end := findEvent(collected, "end", observabilitymodel.EventStatusCompleted)
	if end == nil {
		t.Fatal("end node did not execute")
	}
	output, ok := end.Output.(map[string]any)
	branchOutputs, branchOK := output["outputs"].(map[string]any)
	qualified, qualifiedOK := branchOutputs["qualified"].(map[string]any)
	if !ok || !branchOK || !qualifiedOK || qualified["branch"] != "qualified" {
		t.Fatalf("end output = %#v", end.Output)
	}
}

func TestIfElseLoopReexecutesTheBackEdgeUntilLimit(t *testing.T) {
	definition := &agentdsldto.AgentDefinition{
		ID: "bounded-loop",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "work", Type: agentdsldto.NodeTypeCode, CodeConfig: constantCodeConfig("work")},
			{ID: "route", Type: agentdsldto.NodeTypeIfElse, IfElseConfig: &agentdsldto.IfElseConfig{
				Cases:      []agentdsldto.ConditionCase{{ID: "again", Conditions: []agentdsldto.Condition{{Selector: agentdsldto.Selector{"sys", "input"}, Operator: "not empty"}}}},
				ElseCaseID: "done", Loop: agentdsldto.LoopConfig{Enabled: true, ContinueCaseID: "again", MaxIterations: 2},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "work"}, {From: "work", To: "route"}, {From: "route", To: "work", SourceHandle: "again"}, {From: "route", To: "end", SourceHandle: "done"}},
	}
	events, err := New(staticDSLReader{definition: definition}, nil, nil).Run(context.Background(), definition.ID, workflowdto.RunRequest{Input: "continue"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	completed := 0
	for _, event := range collectEvents(events) {
		if event.NodeID == "work" && event.Status == observabilitymodel.EventStatusCompleted {
			completed++
		}
	}
	if completed != 3 {
		t.Fatalf("work completions = %d, want 3", completed)
	}
}

func TestForNodeIteratesBodyAndCollectsStructuredOutputs(t *testing.T) {
	definition := &agentdsldto.AgentDefinition{
		ID: "for-code",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "each", Type: agentdsldto.NodeTypeFor, ForConfig: &agentdsldto.ForConfig{
				IteratorSelector: agentdsldto.Selector{"sys", "input", "numbers"},
				OutputSelector:   agentdsldto.Selector{"double", "result"},
				ItemVariable:     "item",
				IndexVariable:    "index",
				Parallelism:      2,
				ErrorMode:        forErrorTerminated,
				MaxIterations:    20,
				Body: agentdsldto.Subgraph{
					Nodes: []agentdsldto.Node{
						{ID: "body_start", Type: agentdsldto.NodeTypeTrigger},
						{ID: "double", Type: agentdsldto.NodeTypeCode, CodeConfig: &agentdsldto.CodeConfig{
							Language: "javascript",
							Code:     `function main(inputs) { return inputs.item * 2; }`,
							Inputs: []agentdsldto.VariableBinding{
								{Name: "item", Selector: agentdsldto.Selector{"each", "item"}},
							},
						}},
						{ID: "body_end", Type: agentdsldto.NodeTypeEnd},
					},
					Edges: []agentdsldto.Edge{
						{From: "body_start", To: "double"},
						{From: "double", To: "body_end"},
					},
				},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "each"}, {From: "each", To: "end"}},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil)
	events, err := service.Run(context.Background(), definition.ID, workflowdto.RunRequest{
		Input: map[string]any{"numbers": []any{1, 2, 3}},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	end := findEvent(collectEvents(events), "end", observabilitymodel.EventStatusCompleted)
	if end == nil {
		t.Fatal("end event missing")
	}
	output, ok := end.Output.(map[string]any)
	if !ok {
		t.Fatalf("end output = %#v", end.Output)
	}
	items, ok := output["items"].([]any)
	if !ok || len(items) != 3 || items[0] != float64(2) || items[2] != float64(6) {
		t.Fatalf("for items = %#v", output["items"])
	}
}

func constantCodeConfig(value string) *agentdsldto.CodeConfig {
	return &agentdsldto.CodeConfig{
		Language: "javascript",
		Code:     `function main() { return { branch: "` + value + `" }; }`,
	}
}
