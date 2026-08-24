package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	agentdsldto "ontofly/internal/agentdsl/dto"
	agentrundto "ontofly/internal/agentrun/dto"
	agentrunmodel "ontofly/internal/agentrun/model"
	"ontofly/internal/fundary"
	observabilitymodel "ontofly/internal/observability/model"
	ontologymodel "ontofly/internal/ontology/model"
	skilldto "ontofly/internal/skill/dto"
	workflowdto "ontofly/internal/workflow/dto"
)

func TestOntologyToolRuntimePrefersPublishedRegistryArtifacts(t *testing.T) {
	store := &recordingOntologyArtifactStore{bundle: &ontologymodel.ArtifactBundle{
		Namespace: "default", OntologyID: "business", Version: "2",
		Ontology:     ontologymodel.TTLFile{FileName: "trusted.ttl", Content: "trusted ontology", SHA256: "trusted-hash"},
		Mapping:      ontologymodel.TTLFile{FileName: "trusted-mapping.ttl", Content: "trusted mapping", SHA256: "mapping-hash"},
		Capabilities: &ontologymodel.CapabilityCatalog{SchemaVersion: "1", Capabilities: []ontologymodel.QueryCapability{{ID: "capability:test"}}},
	}}
	service := New(nil, nil, nil).WithOntologyArtifacts(store)
	runtime, err := service.ontologyToolRuntime(context.Background(), "agent", "session", &agentdsldto.AgentDefinition{
		OntologyRef:  &agentdsldto.OntologyReference{Namespace: "default", OntologyID: "business", Version: "2"},
		OntologyFile: &agentdsldto.TTLFile{FileName: "legacy.ttl", Content: "legacy"},
		MappingFile:  &agentdsldto.TTLFile{FileName: "legacy-mapping.ttl", Content: "legacy"},
	})
	if err != nil {
		t.Fatalf("ontologyToolRuntime returned error: %v", err)
	}
	if runtime.Ontology == nil || runtime.Ontology.Content != "trusted ontology" || runtime.Mapping.Content != "trusted mapping" {
		t.Fatalf("runtime = %#v", runtime)
	}
	if runtime.Capabilities == nil || len(runtime.Capabilities.Capabilities) != 1 || runtime.Capabilities.Capabilities[0].ID != "capability:test" {
		t.Fatalf("runtime capabilities = %#v", runtime.Capabilities)
	}
	if store.namespace != "default" || store.ontologyID != "business" || store.version != "2" {
		t.Fatalf("resolved key = %s/%s@%s", store.namespace, store.ontologyID, store.version)
	}
}

type recordingFundaryCatalogLoader struct {
	response   *fundary.CatalogResponse
	err        error
	pipelineID string
	applyRules bool
}

func (l *recordingFundaryCatalogLoader) GetCapabilityCatalog(
	_ context.Context,
	pipelineID string,
	applyRules bool,
) (*fundary.CatalogResponse, error) {
	l.pipelineID = pipelineID
	l.applyRules = applyRules
	return l.response, l.err
}

func TestOntologyToolRuntimeLoadsFundaryCatalog(t *testing.T) {
	catalogJSON, err := json.Marshal(ontologymodel.CapabilityCatalog{
		SchemaVersion: "1",
		Capabilities:  []ontologymodel.QueryCapability{{ID: "capability:fundary"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	loader := &recordingFundaryCatalogLoader{response: &fundary.CatalogResponse{
		PipelineID:      "pipeline-a",
		SchemaID:        "schema-a",
		CatalogJSON:     catalogJSON,
		CompilerVersion: "fundary/v0.1",
		CapabilityCount: 1,
	}}
	store := &recordingOntologyArtifactStore{}
	service := New(nil, nil, nil).
		WithFundaryCatalogs(loader).
		WithOntologyArtifacts(store)

	runtime, err := service.ontologyToolRuntime(
		context.Background(),
		"agent",
		"session",
		&agentdsldto.AgentDefinition{
			FundaryPipeline: &agentdsldto.FundaryPipelineBinding{PipelineID: "pipeline-a", SchemaID: "schema-a"},
			OntologyRef:     &agentdsldto.OntologyReference{Namespace: "default", OntologyID: "ignored", Version: "1"},
		},
	)
	if err != nil {
		t.Fatalf("ontologyToolRuntime returned error: %v", err)
	}
	if loader.pipelineID != "pipeline-a" || !loader.applyRules {
		t.Fatalf("Fundary request = pipeline %q, apply_rules %v", loader.pipelineID, loader.applyRules)
	}
	if runtime.Capabilities == nil ||
		len(runtime.Capabilities.Capabilities) != 1 ||
		runtime.Capabilities.Capabilities[0].ID != "capability:fundary" {
		t.Fatalf("runtime capabilities = %#v", runtime.Capabilities)
	}
	if runtime.SemanticBundleID != "pipeline-a" || runtime.SemanticBundleVersion != "fundary/v0.1" {
		t.Fatalf("runtime bundle = %#v", runtime)
	}
	if store.ontologyID != "" {
		t.Fatalf("ontology_ref fallback was used: %#v", store)
	}
}

func TestOntologyToolRuntimeRejectsInvalidFundaryCatalog(t *testing.T) {
	loader := &recordingFundaryCatalogLoader{response: &fundary.CatalogResponse{
		PipelineID:  "pipeline-a",
		CatalogJSON: []byte(`{"capabilities":[]}`),
	}}
	_, err := New(nil, nil, nil).
		WithFundaryCatalogs(loader).
		ontologyToolRuntime(context.Background(), "agent", "session", &agentdsldto.AgentDefinition{
			FundaryPipeline: &agentdsldto.FundaryPipelineBinding{PipelineID: "pipeline-a"},
		})
	if err == nil || !strings.Contains(err.Error(), "schema_version is required") {
		t.Fatalf("error = %v, want missing schema_version", err)
	}
}

type recordingOntologyArtifactStore struct {
	bundle                         *ontologymodel.ArtifactBundle
	namespace, ontologyID, version string
}

func (s *recordingOntologyArtifactStore) GetArtifacts(
	_ context.Context, namespace, ontologyID, version string,
) (*ontologymodel.ArtifactBundle, error) {
	s.namespace, s.ontologyID, s.version = namespace, ontologyID, version
	return s.bundle, nil
}

func TestRunExecutesLinearChain(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "agent:hello"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)

	if len(collected) != 6 {
		t.Fatalf("event count = %d, want 6", len(collected))
	}
	assertEvent(t, collected[0], "trigger", "trigger", observabilitymodel.EventStatusStarted)
	assertEvent(t, collected[1], "trigger", "trigger", observabilitymodel.EventStatusCompleted)
	assertEvent(t, collected[2], "agent", "agent", observabilitymodel.EventStatusStarted)
	assertEvent(t, collected[3], "agent", "agent", observabilitymodel.EventStatusCompleted)
	assertEvent(t, collected[4], "end", "end", observabilitymodel.EventStatusStarted)
	assertEvent(t, collected[5], "end", "end", observabilitymodel.EventStatusCompleted)

	// End passes through the agent's default output map {text: ...}.
	endOutput, ok := collected[5].Output.(map[string]any)
	if !ok || endOutput["text"] != "agent:hello" {
		t.Fatalf("end output = %#v, want map with text=agent:hello", collected[5].Output)
	}
	if agentRunner.lastRequest.Input != "hello" {
		t.Fatalf("agent input = %q, want hello", agentRunner.lastRequest.Input)
	}
	if collected[0].RunID == "" {
		t.Fatal("run id is empty")
	}
	for _, event := range collected {
		if event.RunID != collected[0].RunID {
			t.Fatalf("run id = %q, want %q", event.RunID, collected[0].RunID)
		}
	}
}

func TestRunExecutesToolNodeWithoutAgent(t *testing.T) {
	dispatcher := &recordingWorkflowSkillDispatcher{response: &skilldto.DispatchResponse{
		Content: `{"risk_level":"safe"}`,
		Data:    map[string]any{"risk_level": "safe"},
	}}
	definition := &agentdsldto.AgentDefinition{
		ID:                "tool-agent",
		SemanticBundleRef: &agentdsldto.SemanticBundleReference{BundleID: "enterprise-query", Version: "1.2.0"},
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "safety", Type: agentdsldto.NodeTypeTool, ToolConfig: &agentdsldto.ToolConfig{
				SkillID: "input_safety", ToolName: "check_input_safety",
				Inputs: []agentdsldto.VariableBinding{{Name: "input", Selector: agentdsldto.Selector{"sys", "input"}}},
			}},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "safety"}, {From: "safety", To: "end"}},
	}
	service := New(staticDSLReader{definition: definition}, nil, nil).WithSkillDispatcher(dispatcher)
	events, err := service.Run(context.Background(), definition.ID, workflowdto.RunRequest{Input: "hello", SessionID: "session-a"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)
	completed := findEvent(collected, "safety", observabilitymodel.EventStatusCompleted)
	if completed == nil {
		t.Fatalf("tool completion missing: %#v", collected)
	}
	output, ok := completed.Output.(map[string]any)
	if !ok || output["content"] == nil || output["data"].(map[string]any)["risk_level"] != "safe" {
		t.Fatalf("tool output = %#v", completed.Output)
	}
	if dispatcher.request.Name != "check_input_safety" || dispatcher.request.AllowedSkillIDs[0] != "input_safety" {
		t.Fatalf("dispatch request = %#v", dispatcher.request)
	}
	if dispatcher.request.Arguments["input"] != "hello" {
		t.Fatalf("tool arguments = %#v", dispatcher.request.Arguments)
	}
	if dispatcher.request.Runtime.SemanticBundleID != "enterprise-query" || dispatcher.request.Runtime.SemanticBundleVersion != "1.2.0" {
		t.Fatalf("runtime bundle = %#v", dispatcher.request.Runtime)
	}
}

func TestRunStreamsTransientTextDeltasWithoutPersistingThem(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "hello", deltas: []string{"hel", "lo"}}
	sink := &recordingEventSink{}
	service := NewWithConfig(dslReader, agentRunner, nil, 4, sink)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hi"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)
	streamed := []observabilitymodel.Event{}
	for _, event := range collected {
		if event.Type == "text_delta" {
			streamed = append(streamed, event)
		}
	}
	if len(streamed) != 2 || streamed[0].Delta != "hel" || streamed[1].Delta != "lo" {
		t.Fatalf("streamed events = %#v", streamed)
	}
	for _, event := range streamed {
		if event.NodeID != "agent" || event.Status != observabilitymodel.EventStatusStreaming {
			t.Fatalf("streamed event = %#v", event)
		}
	}
	if len(sink.events) != 6 {
		t.Fatalf("durable events = %d, want the six node lifecycle events", len(sink.events))
	}
	for _, event := range sink.events {
		if event.Type == "text_delta" {
			t.Fatal("transient delta was written to the observability sink")
		}
	}
}

func TestRunStreamsTextResetWithoutPersistingIt(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "final", resetBeforeDeltas: true, deltas: []string{"final"}}
	sink := &recordingEventSink{}
	service := NewWithConfig(dslReader, agentRunner, nil, 4, sink)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hi"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)
	reset := findEventType(collected, "text_reset")
	if reset == nil || reset.NodeID != "agent" || reset.Status != observabilitymodel.EventStatusStreaming {
		t.Fatalf("reset event = %#v", reset)
	}
	for _, event := range sink.events {
		if event.Type == "text_reset" {
			t.Fatal("transient reset was written to the observability sink")
		}
	}
}

func TestRunStreamsTransientThinkDeltasWithoutPersistingThem(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "hello", thinkDeltas: []string{"let me ", "think"}}
	sink := &recordingEventSink{}
	service := NewWithConfig(dslReader, agentRunner, nil, 4, sink)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hi"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)
	streamed := []observabilitymodel.Event{}
	for _, event := range collected {
		if event.Type == "think_delta" {
			streamed = append(streamed, event)
		}
	}
	if len(streamed) != 2 || streamed[0].Delta != "let me " || streamed[1].Delta != "think" {
		t.Fatalf("think_delta events = %#v", streamed)
	}
	for _, event := range streamed {
		if event.NodeID != "agent" || event.Status != observabilitymodel.EventStatusStreaming {
			t.Fatalf("think_delta event = %#v", event)
		}
	}
	for _, event := range sink.events {
		if event.Type == "think_delta" {
			t.Fatal("transient think_delta was written to the observability sink")
		}
	}
}

func TestCancelledRunDoesNotBlockWithoutAnEventConsumer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan observabilitymodel.Event)
	done := make(chan struct{})
	service := New(staticDSLReader{definition: validWorkflowDefinition()}, &recordingAgentRunner{}, nil)
	cancel()

	go func() {
		service.executeNodes(
			ctx,
			graphRun{runID: "run-cancelled", agentID: "demo-agent"},
			[]agentdsldto.Node{validWorkflowDefinition().Nodes[1]},
			"hello",
			events,
		)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled execution remained blocked on an event send")
	}
}

func TestRunExecutesParallelAgentBranches(t *testing.T) {
	dslReader := staticDSLReader{definition: parallelWorkflowDefinition(agentdsldto.FailureStrategyFailFast)}
	agentRunner := newParallelRecordingAgentRunner(40 * time.Millisecond)
	service := NewWithConfig(dslReader, agentRunner, nil, 3)

	events, err := service.Run(context.Background(), "parallel-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)

	if agentRunner.maxActive < 2 {
		t.Fatalf("max active agents = %d, want at least 2", agentRunner.maxActive)
	}
	if statusCount(collected, observabilitymodel.EventStatusCompleted) != 5 {
		t.Fatalf("completed count = %d, want 5", statusCount(collected, observabilitymodel.EventStatusCompleted))
	}
	endCompleted := findEvent(collected, "end", observabilitymodel.EventStatusCompleted)
	if endCompleted == nil {
		t.Fatal("end completed event not found")
	}
	output, ok := endCompleted.Output.(map[string]any)
	if !ok {
		t.Fatalf("end output = %#v, want fan-in map", endCompleted.Output)
	}
	branchOutputs, ok := output["outputs"].(map[string]any)
	if !ok || len(branchOutputs) != 3 {
		t.Fatalf("branch outputs = %#v, want three branch outputs", output["outputs"])
	}
}

func TestRunFailFastStopsBeforeFanIn(t *testing.T) {
	dslReader := staticDSLReader{definition: parallelWorkflowDefinition(agentdsldto.FailureStrategyFailFast)}
	agentRunner := newParallelRecordingAgentRunner(1 * time.Millisecond)
	agentRunner.failNodeID = "agent_b"
	service := NewWithConfig(dslReader, agentRunner, nil, 3)

	events, err := service.Run(context.Background(), "parallel-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)

	if findEvent(collected, "agent_b", observabilitymodel.EventStatusFailed) == nil {
		t.Fatal("agent_b failed event not found")
	}
	if findEvent(collected, "end", observabilitymodel.EventStatusCompleted) != nil {
		t.Fatal("end completed under fail_fast, want workflow to stop")
	}
}

func TestRunBestEffortContinuesToFanIn(t *testing.T) {
	dslReader := staticDSLReader{definition: parallelWorkflowDefinition(agentdsldto.FailureStrategyBestEffort)}
	agentRunner := newParallelRecordingAgentRunner(1 * time.Millisecond)
	agentRunner.failNodeID = "agent_b"
	service := NewWithConfig(dslReader, agentRunner, nil, 3)

	events, err := service.Run(context.Background(), "parallel-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)

	endCompleted := findEvent(collected, "end", observabilitymodel.EventStatusCompleted)
	if endCompleted == nil {
		t.Fatal("end completed event not found")
	}
	output, ok := endCompleted.Output.(map[string]any)
	if !ok {
		t.Fatalf("end output = %#v, want fan-in map", endCompleted.Output)
	}
	branchErrors, ok := output["errors"].(map[string]string)
	if !ok {
		t.Fatalf("branch errors = %#v, want error map", output["errors"])
	}
	if !strings.Contains(branchErrors["agent_b"], "planned failure") {
		t.Fatalf("agent_b error = %q, want planned failure", branchErrors["agent_b"])
	}
}

func TestRunNodeExecutesSingleAgentNode(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "single:hello"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.RunNode(
		context.Background(),
		"demo-agent",
		"agent",
		workflowdto.RunRequest{Input: "hello"},
	)
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	collected := collectEvents(events)

	if len(collected) != 2 {
		t.Fatalf("event count = %d, want 2", len(collected))
	}
	assertEvent(t, collected[0], "agent", "agent", observabilitymodel.EventStatusStarted)
	assertEvent(t, collected[1], "agent", "agent", observabilitymodel.EventStatusCompleted)
	// Default agent output (no mappings) is a portai-aligned {text: ...} map.
	output, ok := collected[1].Output.(map[string]any)
	if !ok || output["text"] != "single:hello" {
		t.Fatalf("agent output = %#v, want map with text=single:hello", collected[1].Output)
	}
	if agentRunner.lastRequest.NodeID != "agent" {
		t.Fatalf("agent node id = %q, want agent", agentRunner.lastRequest.NodeID)
	}
}

func TestRunNodeAgentDefaultOutputIncludesFinishReasonAndThink(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "hello", think: "reasoning", finishReason: "stop"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.RunNode(context.Background(), "demo-agent", "agent", workflowdto.RunRequest{Input: "x"})
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	collected := collectEvents(events)
	output, ok := collected[len(collected)-1].Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T", collected[len(collected)-1].Output)
	}
	if output["text"] != "hello" || output["finish_reason"] != "stop" || output["think"] != "reasoning" {
		t.Fatalf("agent default output = %#v", output)
	}
}

func TestRunNodeAgentStructuredOutputAddsFieldAlongsideTextAndThink(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[1].AgentConfig.StructuredOutput = agentdsldto.StructuredOutput{
		Enabled: true,
		Schema: agentdsldto.ValueSchema{
			Type: "map",
			Properties: map[string]agentdsldto.ValueSchema{
				"answer": {Type: "string"},
				"score":  {Type: "number"},
			},
		},
	}
	dslReader := staticDSLReader{definition: definition}
	agentRunner := &recordingAgentRunner{responseText: `{"answer":"ok","score":0.9}`, think: "reasoning", finishReason: "stop"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.RunNode(context.Background(), "demo-agent", "agent", workflowdto.RunRequest{Input: "x"})
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	collected := collectEvents(events)
	output, ok := collected[len(collected)-1].Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T", collected[len(collected)-1].Output)
	}
	// structured_output is additive: text/finish_reason/think stay present.
	if output["text"] != `{"answer":"ok","score":0.9}` || output["finish_reason"] != "stop" || output["think"] != "reasoning" {
		t.Fatalf("agent default fields = %#v", output)
	}
	structured, ok := output["structured_output"].(map[string]any)
	if !ok || structured["answer"] != "ok" || structured["score"] != 0.9 {
		t.Fatalf("agent structured_output = %#v", output["structured_output"])
	}
	if agentRunner.lastRequest.ResponseFormat == nil || agentRunner.lastRequest.ResponseFormat.JSONSchema == nil {
		t.Fatal("agent did not request structured response format")
	}
	properties, ok := agentRunner.lastRequest.ResponseFormat.JSONSchema.Schema["properties"].(map[string]any)
	if !ok || len(properties) != 2 {
		t.Fatalf("response schema properties = %#v", agentRunner.lastRequest.ResponseFormat.JSONSchema.Schema["properties"])
	}
}

func TestRunNodeAgentStructuredOutputFailsNodeOnInvalidJSON(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[1].AgentConfig.StructuredOutput = agentdsldto.StructuredOutput{
		Enabled: true,
		Schema: agentdsldto.ValueSchema{
			Type:       "map",
			Properties: map[string]agentdsldto.ValueSchema{"answer": {Type: "string"}},
		},
	}
	dslReader := staticDSLReader{definition: definition}
	agentRunner := &recordingAgentRunner{responseText: "not json"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.RunNode(context.Background(), "demo-agent", "agent", workflowdto.RunRequest{Input: "x"})
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	collected := collectEvents(events)
	if collected[len(collected)-1].Status != observabilitymodel.EventStatusFailed {
		t.Fatalf("status = %q, want failed", collected[len(collected)-1].Status)
	}
}

func codeNodeWithUpstreamBindingDefinition() *agentdsldto.AgentDefinition {
	return &agentdsldto.AgentDefinition{
		ID: "code-agent",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{
				ID:   "code",
				Type: agentdsldto.NodeTypeCode,
				CodeConfig: &agentdsldto.CodeConfig{
					Language: "javascript",
					Code:     "function main(inputs){ return { result: inputs.text }; }",
					Inputs: []agentdsldto.VariableBinding{
						// Selector points at an upstream node that does not exist in
						// single-node isolation, so resolution fails unless overridden.
						{Name: "text", Selector: agentdsldto.Selector{"upstream", "value"}},
					},
				},
			},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "code"}, {From: "code", To: "end"}},
	}
}

func TestRunNodeFailsWhenInputSelectorHasNoUpstream(t *testing.T) {
	dslReader := staticDSLReader{definition: codeNodeWithUpstreamBindingDefinition()}
	service := New(dslReader, &recordingAgentRunner{}, nil)

	events, err := service.RunNode(
		context.Background(),
		"code-agent",
		"code",
		workflowdto.RunRequest{Input: "hello"},
	)
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	collected := collectEvents(events)
	if len(collected) != 2 {
		t.Fatalf("event count = %d, want 2", len(collected))
	}
	if collected[1].Status != observabilitymodel.EventStatusFailed {
		t.Fatalf("status = %q, want failed", collected[1].Status)
	}
}

func TestRunNodeUsesInputOverridesForDeclaredVariables(t *testing.T) {
	dslReader := staticDSLReader{definition: codeNodeWithUpstreamBindingDefinition()}
	service := New(dslReader, &recordingAgentRunner{}, nil)

	events, err := service.RunNode(
		context.Background(),
		"code-agent",
		"code",
		workflowdto.RunRequest{
			Input:          "hello",
			InputOverrides: map[string]any{"text": "overridden"},
		},
	)
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	collected := collectEvents(events)
	if len(collected) != 2 {
		t.Fatalf("event count = %d, want 2", len(collected))
	}
	assertEvent(t, collected[1], "code", "code", observabilitymodel.EventStatusCompleted)
	output, ok := collected[1].Output.(map[string]any)
	if !ok {
		t.Fatalf("output type = %T, want map[string]any", collected[1].Output)
	}
	if output["result"] != "overridden" {
		t.Fatalf("output result = %#v, want overridden", output["result"])
	}
}

func TestRunInterpolatesSystemPromptPlaceholders(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[1].AgentConfig.SystemPrompt = "Hello {{#sys.input.name#}}, unresolved stays as {{#missing.value#}}."
	dslReader := staticDSLReader{definition: definition}
	agentRunner := &recordingAgentRunner{responseText: "agent:hi"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{
		Input: map[string]any{"name": "Ada"},
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	_ = collectEvents(events)

	want := "Hello Ada, unresolved stays as {{#missing.value#}}."
	if agentRunner.lastRequest.Config.SystemPrompt != want {
		t.Fatalf("system prompt = %q, want %q", agentRunner.lastRequest.Config.SystemPrompt, want)
	}
	if definition.Nodes[1].AgentConfig.SystemPrompt == want {
		t.Fatal("interpolation mutated the original agent config")
	}
}

func TestRunAppliesTriggerInputDefaults(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[0].TriggerConfig = &agentdsldto.TriggerConfig{
		Variables: []agentdsldto.TriggerVariable{
			{Name: "market", Default: "HK"},
			{Name: "symbol", Required: true},
		},
	}
	definition.Nodes[1].AgentConfig.SystemPrompt = "{{#sys.input.market#}}/{{#sys.input.symbol#}}"
	agentRunner := &recordingAgentRunner{responseText: "ok"}
	service := New(staticDSLReader{definition: definition}, agentRunner, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{
		Input: map[string]any{"symbol": "00700"},
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	_ = collectEvents(events)
	if got := agentRunner.lastRequest.Config.SystemPrompt; got != "HK/00700" {
		t.Fatalf("system prompt = %q, want HK/00700", got)
	}
}

func TestRunRejectsMissingRequiredTriggerInput(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[0].TriggerConfig = &agentdsldto.TriggerConfig{
		Variables: []agentdsldto.TriggerVariable{{Name: "symbol", Required: true}},
	}
	service := New(staticDSLReader{definition: definition}, &recordingAgentRunner{}, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{
		Input: map[string]any{"other": "x"},
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)
	if len(collected) == 0 || collected[len(collected)-1].Status != observabilitymodel.EventStatusFailed {
		t.Fatalf("expected a failed event for missing required input, got %#v", collected)
	}
}

func TestRunInterpolatesEnvAndIgnoresLegacySyntax(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.EnvironmentVariables = []agentdsldto.EnvVariableDecl{{Name: "region", Value: "HK"}}
	// New #...# syntax resolves; legacy {{sys.input.name}} is left untouched.
	definition.Nodes[1].AgentConfig.SystemPrompt = "env={{#env.region#}} legacy={{sys.input.name}}"
	agentRunner := &recordingAgentRunner{responseText: "ok"}
	service := New(staticDSLReader{definition: definition}, agentRunner, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{
		Input: map[string]any{"name": "Ada"},
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	_ = collectEvents(events)

	want := "env=HK legacy={{sys.input.name}}"
	if agentRunner.lastRequest.Config.SystemPrompt != want {
		t.Fatalf("system prompt = %q, want %q", agentRunner.lastRequest.Config.SystemPrompt, want)
	}
}

func TestResumeInterpolatesSystemPromptPlaceholders(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[1].AgentConfig.SystemPrompt = "Continue for {{#sys.input.name#}} using {{#agent.draft#}}."
	dslReader := staticDSLReader{definition: definition}
	agentRunner := &recordingAgentRunner{responseText: "agent:resumed"}
	store := &staticSnapshotStore{snapshot: &agentrunmodel.RunSnapshot{
		RunID:         "run-1",
		AgentID:       "demo-agent",
		State:         agentrunmodel.RunStateWaitingHuman,
		SuspendedNode: "agent",
		Input:         map[string]any{"name": "Ada"},
		Outputs:       map[string]any{"agent": map[string]any{"draft": "outline"}},
	}}
	service := New(dslReader, agentRunner, nil).WithSnapshotStore(store)

	events, err := service.Resume(context.Background(), "run-1", workflowdto.ResumeRequest{HumanInput: "looks good"})
	if err != nil {
		t.Fatalf("Resume returned error: %v", err)
	}
	_ = collectEvents(events)

	want := "Continue for Ada using outline."
	if agentRunner.lastResumeRequest.Config.SystemPrompt != want {
		t.Fatalf("resumed system prompt = %q, want %q", agentRunner.lastResumeRequest.Config.SystemPrompt, want)
	}
}

func TestResumeAgentPreservesStructuredOutputContract(t *testing.T) {
	definition := validWorkflowDefinition()
	definition.Nodes[1].AgentConfig.StructuredOutput = agentdsldto.StructuredOutput{
		Enabled: true,
		Schema: agentdsldto.ValueSchema{
			Type:       "map",
			Properties: map[string]agentdsldto.ValueSchema{"answer": {Type: "string"}},
		},
	}
	agentRunner := &recordingAgentRunner{responseText: `{"answer":"ok"}`}
	store := &staticSnapshotStore{snapshot: &agentrunmodel.RunSnapshot{
		RunID:          "run-structured-resume",
		AgentID:        "demo-agent",
		State:          agentrunmodel.RunStateWaitingHuman,
		SuspendedNode:  "agent",
		Input:          "question",
		CompletedNodes: []string{"trigger"},
		Outputs:        map[string]any{"trigger": "question"},
	}}
	service := New(staticDSLReader{definition: definition}, agentRunner, nil).WithSnapshotStore(store)

	events, err := service.Resume(context.Background(), "run-structured-resume", workflowdto.ResumeRequest{HumanInput: "approved"})
	if err != nil {
		t.Fatalf("Resume returned error: %v", err)
	}
	collected := collectEvents(events)
	if agentRunner.lastResumeRequest.ResponseFormat == nil || agentRunner.lastResumeRequest.ResponseFormat.JSONSchema == nil {
		t.Fatal("resumed agent did not receive its structured response format")
	}
	for _, event := range collected {
		if event.NodeID != "agent" || event.Status != observabilitymodel.EventStatusCompleted {
			continue
		}
		output, ok := event.Output.(map[string]any)
		if !ok || output["text"] != `{"answer":"ok"}` {
			t.Fatalf("resumed output = %#v", event.Output)
		}
		structured, ok := output["structured_output"].(map[string]any)
		if !ok || structured["answer"] != "ok" {
			t.Fatalf("resumed structured output = %#v", output["structured_output"])
		}
		return
	}
	t.Fatal("resumed agent completion event was not emitted")
}

func TestDraftDebugRunsUseDraftDefinition(t *testing.T) {
	published := validWorkflowDefinition()
	draft := validWorkflowDefinition()
	draft.Nodes[1].AgentConfig.Provider = "deepseek"
	draft.Nodes[1].AgentConfig.ModelID = "deepseek-v4-flash"
	dslReader := staticDSLReader{definition: published, draft: draft}
	agentRunner := &recordingAgentRunner{responseText: "draft:hello"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.RunDraft(
		context.Background(),
		"demo-agent",
		workflowdto.RunRequest{Input: "hello"},
	)
	if err != nil {
		t.Fatalf("RunDraft returned error: %v", err)
	}
	_ = collectEvents(events)
	if agentRunner.lastRequest.Config.Provider != "deepseek" || agentRunner.lastRequest.Config.ModelID != "deepseek-v4-flash" {
		t.Fatalf("draft workflow config = %#v, want DeepSeek draft config", agentRunner.lastRequest.Config)
	}

	events, err = service.RunDraftNode(
		context.Background(),
		"demo-agent",
		"agent",
		workflowdto.RunRequest{Input: "hello"},
	)
	if err != nil {
		t.Fatalf("RunDraftNode returned error: %v", err)
	}
	_ = collectEvents(events)
	if agentRunner.lastRequest.Config.Provider != "deepseek" || agentRunner.lastRequest.Config.ModelID != "deepseek-v4-flash" {
		t.Fatalf("draft node config = %#v, want DeepSeek draft config", agentRunner.lastRequest.Config)
	}

	events, err = service.RunNode(
		context.Background(),
		"demo-agent",
		"agent",
		workflowdto.RunRequest{Input: "hello"},
	)
	if err != nil {
		t.Fatalf("RunNode returned error: %v", err)
	}
	_ = collectEvents(events)
	if agentRunner.lastRequest.Config.Provider != "anthropic" {
		t.Fatalf("published node provider = %q, want anthropic", agentRunner.lastRequest.Config.Provider)
	}
}

func TestDraftDebugPrefersRunnableDraftValidation(t *testing.T) {
	reader := &validatingDraftReader{
		staticDSLReader: staticDSLReader{definition: validWorkflowDefinition()},
		err:             fmt.Errorf("draft configuration is incomplete"),
	}
	service := New(reader, &recordingAgentRunner{responseText: "unused"}, nil)

	if _, err := service.RunDraft(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hello"}); err == nil {
		t.Fatal("RunDraft should return the runnable draft validation error")
	}
	if reader.calls != 1 {
		t.Fatalf("GetRunnableDraft calls = %d, want 1", reader.calls)
	}
}

func TestRunPassesSessionIDToAgentNode(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "agent:hello"}
	service := New(dslReader, agentRunner, nil)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{
		Input:     "hello",
		SessionID: "session-a",
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	_ = collectEvents(events)

	if agentRunner.lastRequest.SessionID != "session-a" {
		t.Fatalf("session id = %q, want session-a", agentRunner.lastRequest.SessionID)
	}
}

func TestRunRecordsTraceEvents(t *testing.T) {
	dslReader := staticDSLReader{definition: validWorkflowDefinition()}
	agentRunner := &recordingAgentRunner{responseText: "agent:hello"}
	sink := &recordingEventSink{}
	service := NewWithConfig(dslReader, agentRunner, nil, 4, sink)

	events, err := service.Run(context.Background(), "demo-agent", workflowdto.RunRequest{Input: "hello"})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	collected := collectEvents(events)

	if len(sink.events) != len(collected) {
		t.Fatalf("recorded events = %d, want %d", len(sink.events), len(collected))
	}
	if sink.events[0].NodeID != "trigger" || sink.events[len(sink.events)-1].NodeID != "end" {
		t.Fatalf("recorded events = %#v, want trigger through end", sink.events)
	}
}

type staticDSLReader struct {
	definition *agentdsldto.AgentDefinition
	draft      *agentdsldto.AgentDefinition
	pinned     *agentdsldto.AgentDefinition
	pinnedUID  string
	pinnedID   uint64
}

type recordingWorkflowSkillDispatcher struct {
	request  skilldto.DispatchRequest
	response *skilldto.DispatchResponse
}

func (d *recordingWorkflowSkillDispatcher) Dispatch(_ context.Context, request skilldto.DispatchRequest) (*skilldto.DispatchResponse, error) {
	d.request = request
	return d.response, nil
}

type validatingDraftReader struct {
	staticDSLReader
	err   error
	calls int
}

func (r *validatingDraftReader) GetRunnableDraft(context.Context, string) (*agentdsldto.AgentDefinition, error) {
	r.calls++
	return nil, r.err
}

func (r staticDSLReader) GetDefinition(ctx context.Context, agentID string) (*agentdsldto.AgentDefinition, error) {
	_ = ctx
	_ = agentID
	return r.definition, nil
}

func (r staticDSLReader) GetDraft(ctx context.Context, agentID string) (*agentdsldto.AgentDefinition, error) {
	_ = ctx
	_ = agentID
	if r.draft != nil {
		return r.draft, nil
	}
	return r.definition, nil
}

func (r *staticDSLReader) GetDefinitionRecord(
	_ context.Context,
	agentUID string,
	recordID uint64,
) (*agentdsldto.AgentDefinition, error) {
	r.pinnedUID = agentUID
	r.pinnedID = recordID
	return r.pinned, nil
}

type recordingAgentRunner struct {
	responseText      string
	think             string
	finishReason      string
	lastRequest       agentrundto.RunAgentRequest
	responseFormats   []*agentrundto.ResponseFormat
	lastResumeRequest agentrundto.ResumeAgentRequest
	deltas            []string
	thinkDeltas       []string
	resetBeforeDeltas bool
	todos             []agentrundto.TodoItem
	suspension        *agentrundto.Suspension
}

type staticSnapshotStore struct {
	snapshot *agentrunmodel.RunSnapshot
}

func (s *staticSnapshotStore) Save(context.Context, agentrunmodel.RunSnapshot) error { return nil }

func (s *staticSnapshotStore) Get(ctx context.Context, runID string) (*agentrunmodel.RunSnapshot, error) {
	_ = ctx
	_ = runID
	return s.snapshot, nil
}

func (s *staticSnapshotStore) Delete(context.Context, string) error { return nil }

type recordingEventSink struct {
	events []observabilitymodel.Event
}

func (s *recordingEventSink) RecordEvent(ctx context.Context, event observabilitymodel.Event) error {
	_ = ctx
	s.events = append(s.events, event)
	return nil
}

func (r *recordingAgentRunner) RunAgent(
	ctx context.Context,
	request agentrundto.RunAgentRequest,
) (*agentrundto.RunAgentResponse, error) {
	_ = ctx
	r.lastRequest = request
	r.responseFormats = append(r.responseFormats, request.ResponseFormat)
	if r.resetBeforeDeltas && request.OnTextReset != nil {
		request.OnTextReset()
	}
	for _, delta := range r.deltas {
		if request.OnTextDelta != nil {
			request.OnTextDelta(delta)
		}
	}
	for _, delta := range r.thinkDeltas {
		if request.OnThinkDelta != nil {
			request.OnThinkDelta(delta)
		}
	}
	if len(r.todos) > 0 && request.OnTodoUpdate != nil {
		request.OnTodoUpdate(r.todos)
	}
	if r.suspension != nil {
		return &agentrundto.RunAgentResponse{Suspended: true, Suspension: r.suspension}, nil
	}
	return &agentrundto.RunAgentResponse{Text: r.responseText, Think: r.think, FinishReason: r.finishReason, Todos: r.todos}, nil
}

func (r *recordingAgentRunner) ResumeAgent(
	ctx context.Context,
	request agentrundto.ResumeAgentRequest,
) (*agentrundto.RunAgentResponse, error) {
	_ = ctx
	r.lastResumeRequest = request
	if r.resetBeforeDeltas && request.OnTextReset != nil {
		request.OnTextReset()
	}
	for _, delta := range r.deltas {
		if request.OnTextDelta != nil {
			request.OnTextDelta(delta)
		}
	}
	for _, delta := range r.thinkDeltas {
		if request.OnThinkDelta != nil {
			request.OnThinkDelta(delta)
		}
	}
	if len(r.todos) > 0 && request.OnTodoUpdate != nil {
		request.OnTodoUpdate(r.todos)
	}
	return &agentrundto.RunAgentResponse{Text: r.responseText, Todos: r.todos}, nil
}

func findEventType(events []observabilitymodel.Event, eventType string) *observabilitymodel.Event {
	for index := range events {
		if events[index].Type == eventType {
			return &events[index]
		}
	}
	return nil
}

type parallelRecordingAgentRunner struct {
	delay      time.Duration
	failNodeID string

	mu        sync.Mutex
	active    int
	maxActive int
}

func newParallelRecordingAgentRunner(delay time.Duration) *parallelRecordingAgentRunner {
	return &parallelRecordingAgentRunner{
		delay: delay,
	}
}

func (r *parallelRecordingAgentRunner) RunAgent(
	ctx context.Context,
	request agentrundto.RunAgentRequest,
) (*agentrundto.RunAgentResponse, error) {
	r.mu.Lock()
	r.active++
	if r.active > r.maxActive {
		r.maxActive = r.active
	}
	r.mu.Unlock()

	timer := time.NewTimer(r.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		r.decrement()
		return nil, ctx.Err()
	case <-timer.C:
	}
	r.decrement()

	if request.NodeID == r.failNodeID {
		return nil, fmt.Errorf("planned failure for %s", request.NodeID)
	}
	return &agentrundto.RunAgentResponse{Text: "output:" + request.NodeID}, nil
}

func (r *parallelRecordingAgentRunner) ResumeAgent(
	ctx context.Context,
	request agentrundto.ResumeAgentRequest,
) (*agentrundto.RunAgentResponse, error) {
	_ = ctx
	return &agentrundto.RunAgentResponse{Text: "resumed:" + request.NodeID}, nil
}

func (r *parallelRecordingAgentRunner) decrement() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active--
}

func collectEvents(events <-chan observabilitymodel.Event) []observabilitymodel.Event {
	collected := []observabilitymodel.Event{}
	for event := range events {
		collected = append(collected, event)
	}
	return collected
}

func assertEvent(
	t *testing.T,
	event observabilitymodel.Event,
	nodeID string,
	nodeType string,
	status observabilitymodel.EventStatus,
) {
	t.Helper()
	if event.NodeID != nodeID {
		t.Fatalf("node id = %q, want %q", event.NodeID, nodeID)
	}
	if event.NodeType != nodeType {
		t.Fatalf("node type = %q, want %q", event.NodeType, nodeType)
	}
	if event.Status != status {
		t.Fatalf("status = %q, want %q", event.Status, status)
	}
}

func statusCount(events []observabilitymodel.Event, status observabilitymodel.EventStatus) int {
	count := 0
	for _, event := range events {
		if event.Status == status {
			count++
		}
	}
	return count
}

func findEvent(
	events []observabilitymodel.Event,
	nodeID string,
	status observabilitymodel.EventStatus,
) *observabilitymodel.Event {
	for index := range events {
		if events[index].NodeID == nodeID && events[index].Status == status {
			return &events[index]
		}
	}
	return nil
}

func validWorkflowDefinition() *agentdsldto.AgentDefinition {
	return &agentdsldto.AgentDefinition{
		ID: "demo-agent",
		Nodes: []agentdsldto.Node{
			{
				ID:   "trigger",
				Type: agentdsldto.NodeTypeTrigger,
			},
			{
				ID:   "agent",
				Type: agentdsldto.NodeTypeAgent,
				AgentConfig: &agentdsldto.AgentConfig{
					Provider:     "anthropic",
					ModelID:      "claude-3-5-sonnet-latest",
					SystemPrompt: "Answer directly.",
					Temperature:  0.2,
				},
			},
			{
				ID:   "end",
				Type: agentdsldto.NodeTypeEnd,
			},
		},
		Edges: []agentdsldto.Edge{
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

func parallelWorkflowDefinition(strategy agentdsldto.FailureStrategy) *agentdsldto.AgentDefinition {
	return &agentdsldto.AgentDefinition{
		ID: "parallel-agent",
		Execution: agentdsldto.ExecutionConfig{
			FailureStrategy: strategy,
		},
		Nodes: []agentdsldto.Node{
			{
				ID:   "trigger",
				Type: agentdsldto.NodeTypeTrigger,
			},
			agentNode("agent_a"),
			agentNode("agent_b"),
			agentNode("agent_c"),
			{
				ID:   "end",
				Type: agentdsldto.NodeTypeEnd,
			},
		},
		Edges: []agentdsldto.Edge{
			{
				From: "trigger",
				To:   "agent_a",
			},
			{
				From: "trigger",
				To:   "agent_b",
			},
			{
				From: "trigger",
				To:   "agent_c",
			},
			{
				From: "agent_a",
				To:   "end",
			},
			{
				From: "agent_b",
				To:   "end",
			},
			{
				From: "agent_c",
				To:   "end",
			},
		},
	}
}

func agentNode(id string) agentdsldto.Node {
	return agentdsldto.Node{
		ID:   id,
		Type: agentdsldto.NodeTypeAgent,
		AgentConfig: &agentdsldto.AgentConfig{
			Provider:     "anthropic",
			ModelID:      "claude-3-5-sonnet-latest",
			SystemPrompt: "Answer directly.",
			Temperature:  0.2,
		},
	}
}
