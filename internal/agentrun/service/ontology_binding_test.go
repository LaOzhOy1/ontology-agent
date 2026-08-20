package service

import (
	"context"
	"testing"

	"ontofly/internal/agentrun/dto"
)

func TestInjectOntologyBindingArgsWithoutBinding(t *testing.T) {
	args := map[string]any{"question": "hi"}
	result := InjectOntologyBindingArgs(nil, map[string]bool{"ontology_id": true}, args)
	if len(result) != 1 || result["question"] != "hi" {
		t.Fatalf("args = %#v, want unchanged", result)
	}
}

func TestInjectOntologyBindingArgsFillsDeclaredDefaults(t *testing.T) {
	binding := &dto.OntologyBinding{
		OntologyID: "ontobiz-enterprise",
		Version:    "1",
		MappingIDs: []string{"mapping-a", "mapping-b"},
	}
	declared := map[string]bool{"ontology_id": true, "version": true, "mapping_ids": true, "question": true}

	result := InjectOntologyBindingArgs(binding, declared, map[string]any{"question": "hi"})

	if result["ontology_id"] != "ontobiz-enterprise" || result["version"] != "1" {
		t.Fatalf("args = %#v", result)
	}
	mappingIDs, ok := result["mapping_ids"].([]string)
	if !ok || len(mappingIDs) != 2 || mappingIDs[0] != "mapping-a" || mappingIDs[1] != "mapping-b" {
		t.Fatalf("mapping_ids = %#v", result["mapping_ids"])
	}
	if result["question"] != "hi" {
		t.Fatalf("question = %#v", result["question"])
	}
}

func TestInjectOntologyBindingArgsDoesNotMutateInput(t *testing.T) {
	args := map[string]any{"question": "hi"}
	result := InjectOntologyBindingArgs(
		&dto.OntologyBinding{OntologyID: "enterprise"},
		map[string]bool{"ontology_id": true, "question": true},
		args,
	)
	if _, exists := args["ontology_id"]; exists {
		t.Fatalf("input args were mutated: %#v", args)
	}
	result["question"] = "changed"
	if args["question"] != "hi" {
		t.Fatalf("result aliases input args: input=%#v result=%#v", args, result)
	}
}

func TestInjectOntologyBindingArgsDoesNotOverrideModelValues(t *testing.T) {
	binding := &dto.OntologyBinding{OntologyID: "bound", Version: "1", MappingIDs: []string{"mapping-a"}}
	declared := map[string]bool{"ontology_id": true, "version": true, "mapping_ids": true}
	args := map[string]any{"ontology_id": "model-chosen", "mapping_ids": []any{"model-mapping"}}

	result := InjectOntologyBindingArgs(binding, declared, args)

	if result["ontology_id"] != "model-chosen" {
		t.Fatalf("ontology_id overridden: %#v", result)
	}
	if result["version"] != "1" {
		t.Fatalf("version not injected: %#v", result)
	}
	ids, ok := result["mapping_ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != "model-mapping" {
		t.Fatalf("mapping_ids overridden: %#v", result)
	}
}

func TestInjectOntologyBindingArgsSkipsUndeclaredParameters(t *testing.T) {
	binding := &dto.OntologyBinding{OntologyID: "ontobiz-enterprise", Version: "1", MappingIDs: []string{"mapping-a"}}
	// A tool that only declares ontology_id (like execute_sparql) must not
	// receive version/mapping_ids.
	declared := map[string]bool{"sparql": true, "ontology_id": true}

	result := InjectOntologyBindingArgs(binding, declared, map[string]any{"sparql": "SELECT ..."})

	if result["ontology_id"] != "ontobiz-enterprise" {
		t.Fatalf("ontology_id not injected: %#v", result)
	}
	if _, exists := result["version"]; exists {
		t.Fatalf("version must not be injected into an undeclaring tool: %#v", result)
	}
	if _, exists := result["mapping_ids"]; exists {
		t.Fatalf("mapping_ids must not be injected into an undeclaring tool: %#v", result)
	}
}

func TestInjectOntologyBindingArgsSkipsEmptyBindingValues(t *testing.T) {
	declared := map[string]bool{"ontology_id": true, "version": true, "mapping_ids": true}

	result := InjectOntologyBindingArgs(&dto.OntologyBinding{}, declared, nil)

	if len(result) != 0 {
		t.Fatalf("args = %#v, want no injection from an empty binding", result)
	}
}

func TestInjectOntologyBindingArgsReplacesBlankModelValues(t *testing.T) {
	binding := &dto.OntologyBinding{
		OntologyID: "ontobiz-enterprise",
		Version:    "2",
		MappingIDs: []string{"mapping-a"},
	}
	declared := map[string]bool{"ontology_id": true, "version": true, "mapping_ids": true}
	// The model sometimes echoes schema-required parameters back as blank
	// placeholders instead of omitting them; those must not block injection.
	args := map[string]any{"ontology_id": "", "version": "  ", "mapping_ids": []any{}}

	result := InjectOntologyBindingArgs(binding, declared, args)

	if result["ontology_id"] != "ontobiz-enterprise" || result["version"] != "2" {
		t.Fatalf("args = %#v", result)
	}
	mappingIDs, ok := result["mapping_ids"].([]string)
	if !ok || len(mappingIDs) != 1 || mappingIDs[0] != "mapping-a" {
		t.Fatalf("mapping_ids = %#v", result["mapping_ids"])
	}
}

func TestSchemaPropertyNames(t *testing.T) {
	names := schemaPropertyNames(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"ontology_id": map[string]any{"type": "string"},
			"question":    map[string]any{"type": "string"},
		},
	})
	if !names["ontology_id"] || !names["question"] || len(names) != 2 {
		t.Fatalf("names = %#v", names)
	}
	if got := schemaPropertyNames(map[string]any{"type": "object"}); got != nil {
		t.Fatalf("names = %#v, want nil without properties", got)
	}
}

type recordingMCPTools struct {
	tools       []MCPTool
	calledName  string
	calledArgs  map[string]any
	calledCount int
}

func (m *recordingMCPTools) ListTools(ctx context.Context, serverID string) ([]MCPTool, error) {
	_ = ctx
	_ = serverID
	return m.tools, nil
}

func (m *recordingMCPTools) CallTool(ctx context.Context, serverID string, name string, arguments map[string]any) (string, error) {
	_ = ctx
	_ = serverID
	m.calledName = name
	m.calledArgs = arguments
	m.calledCount++
	return "tool result", nil
}

type mcpToolLoopAdapter struct {
	calls int
}

func (a *mcpToolLoopAdapter) Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error) {
	_ = ctx
	_ = request
	a.calls++
	if a.calls == 1 {
		return &dto.RunAgentResponse{
			ToolCalls: []dto.ToolCall{{
				ID:        "call-1",
				Name:      "get_query_context",
				Arguments: map[string]any{"question": "企业的注册资本"},
			}},
		}, nil
	}
	return &dto.RunAgentResponse{Text: "final answer"}, nil
}

func TestRunAgentInjectsOntologyBindingIntoMCPToolCall(t *testing.T) {
	mcp := &recordingMCPTools{tools: []MCPTool{{
		Name: "get_query_context",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ontology_id": map[string]any{"type": "string"},
				"version":     map[string]any{"type": "string"},
				"mapping_ids": map[string]any{"type": "array"},
				"question":    map[string]any{"type": "string"},
			},
		},
	}}}
	service := New(&mcpToolLoopAdapter{}, nil).WithMCPTools(mcp)

	response, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "hi",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "test-model", MCPServerIDs: []string{"ontology-service"}},
		ToolRuntime: dto.ToolRuntimeContext{
			OntologyBinding: &dto.OntologyBinding{
				OntologyID: "ontobiz-enterprise",
				Version:    "1",
				MappingIDs: []string{"mapping-a"},
			},
		},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if response.Text != "final answer" || mcp.calledCount != 1 {
		t.Fatalf("response = %#v, mcp calls = %d", response, mcp.calledCount)
	}
	if mcp.calledName != "get_query_context" {
		t.Fatalf("called tool = %q", mcp.calledName)
	}
	if mcp.calledArgs["ontology_id"] != "ontobiz-enterprise" || mcp.calledArgs["version"] != "1" {
		t.Fatalf("injected args = %#v", mcp.calledArgs)
	}
	mappingIDs, ok := mcp.calledArgs["mapping_ids"].([]string)
	if !ok || len(mappingIDs) != 1 || mappingIDs[0] != "mapping-a" {
		t.Fatalf("mapping_ids = %#v", mcp.calledArgs["mapping_ids"])
	}
	if mcp.calledArgs["question"] != "企业的注册资本" {
		t.Fatalf("question = %#v", mcp.calledArgs["question"])
	}
}

func TestRunAgentWithoutOntologyBindingLeavesMCPArgsUntouched(t *testing.T) {
	mcp := &recordingMCPTools{tools: []MCPTool{{
		Name: "get_query_context",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"question": map[string]any{"type": "string"}},
		},
	}}}
	service := New(&mcpToolLoopAdapter{}, nil).WithMCPTools(mcp)

	_, err := service.RunAgent(context.Background(), dto.RunAgentRequest{
		RunID: "run-a", NodeID: "agent", Input: "hi",
		Config: dto.AgentConfig{Provider: "anthropic", ModelID: "test-model", MCPServerIDs: []string{"ontology-service"}},
	})
	if err != nil {
		t.Fatalf("RunAgent returned error: %v", err)
	}
	if len(mcp.calledArgs) != 1 || mcp.calledArgs["question"] != "企业的注册资本" {
		t.Fatalf("args = %#v, want model arguments only", mcp.calledArgs)
	}
}
