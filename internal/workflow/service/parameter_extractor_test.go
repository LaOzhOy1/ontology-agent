package service

import (
	"context"
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

func extractorDefinition() *agentdsldto.AgentDefinition {
	return &agentdsldto.AgentDefinition{
		ID: "extract",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "extract", Type: agentdsldto.NodeTypeParamExtr, ParamExtrConfig: &agentdsldto.ParameterExtractConfig{
				Provider: "anthropic", ModelID: "claude-3-5-sonnet-latest", Temperature: 0,
				Instruction: "Extract stock fields.",
				Parameters: []agentdsldto.ExtractorParameter{
					{Name: "symbol", Type: "string", Required: true},
					{Name: "market", Type: "string", Enum: []string{"US", "HK", "CN"}},
				},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "extract"}, {From: "extract", To: "end"}},
	}
}

func TestParameterExtractorSuccess(t *testing.T) {
	runner := &recordingAgentRunner{responseText: "```json\n{\"symbol\":\"00700.HK\",\"market\":\"HK\"}\n```"}
	service := New(staticDSLReader{definition: extractorDefinition()}, runner, nil)

	events, err := service.Run(context.Background(), "extract", workflowdto.RunRequest{Input: "腾讯港股"})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	node := findEvent(collectEvents(events), "extract", observabilitymodel.EventStatusCompleted)
	if node == nil {
		t.Fatal("extractor did not complete")
	}
	out, ok := node.Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T", node.Output)
	}
	if out["symbol"] != "00700.HK" || out["market"] != "HK" {
		t.Fatalf("extracted = %#v", out)
	}
	if out["__is_success"] != 1 {
		t.Fatalf("__is_success = %#v, want 1", out["__is_success"])
	}
	// The extractor receives the query as its agent input.
	if runner.lastRequest.Input != "腾讯港股" {
		t.Fatalf("extractor input = %q", runner.lastRequest.Input)
	}
	if runner.lastRequest.ResponseFormat == nil || runner.lastRequest.ResponseFormat.JSONSchema == nil {
		t.Fatal("extractor did not request structured response format")
	}
	schema := runner.lastRequest.ResponseFormat.JSONSchema.Schema
	if schema["type"] != "object" {
		t.Fatalf("response schema = %#v", schema)
	}
}

func TestParameterExtractorMissingRequiredMarksFailure(t *testing.T) {
	runner := &recordingAgentRunner{responseText: `{"market":"HK"}`}
	service := New(staticDSLReader{definition: extractorDefinition()}, runner, nil)

	events, err := service.Run(context.Background(), "extract", workflowdto.RunRequest{Input: "港股"})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	node := findEvent(collectEvents(events), "extract", observabilitymodel.EventStatusCompleted)
	if node == nil {
		t.Fatal("extractor did not complete")
	}
	out := node.Output.(map[string]any)
	if out["__is_success"] != 0 {
		t.Fatalf("__is_success = %#v, want 0", out["__is_success"])
	}
	if out["__reason"] == "" {
		t.Fatal("expected a failure reason")
	}
	if out["symbol"] != "" {
		t.Fatalf("missing symbol should zero to empty string, got %#v", out["symbol"])
	}
}

func TestParameterExtractorInvalidJSONMarksFailure(t *testing.T) {
	runner := &recordingAgentRunner{responseText: "sorry, I cannot help"}
	service := New(staticDSLReader{definition: extractorDefinition()}, runner, nil)

	events, err := service.Run(context.Background(), "extract", workflowdto.RunRequest{Input: "x"})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	node := findEvent(collectEvents(events), "extract", observabilitymodel.EventStatusCompleted)
	out := node.Output.(map[string]any)
	if out["__is_success"] != 0 {
		t.Fatalf("__is_success = %#v, want 0", out["__is_success"])
	}
}
