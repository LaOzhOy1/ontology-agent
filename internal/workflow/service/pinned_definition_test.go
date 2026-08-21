package service

import (
	"context"
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
)

func TestRunPinnedLoadsExactDefinitionRecord(t *testing.T) {
	pinned := &agentdsldto.AgentDefinition{
		ID: "agent-key",
		Nodes: []agentdsldto.Node{
			{ID: "trigger", Type: agentdsldto.NodeTypeTrigger},
			{ID: "end", Type: agentdsldto.NodeTypeEnd},
		},
		Edges: []agentdsldto.Edge{{From: "trigger", To: "end"}},
	}
	reader := &staticDSLReader{pinned: pinned}
	service := New(reader, nil, nil)
	events, err := service.RunPinned(
		context.Background(), "persisted-run", "agent-uid", 42, workflowdto.RunRequest{Input: "hello"},
	)
	if err != nil {
		t.Fatal(err)
	}
	end := findEvent(collectEvents(events), "end", observabilitymodel.EventStatusCompleted)
	if end == nil {
		t.Fatal("pinned definition End node did not complete")
	}
	if reader.pinnedUID != "agent-uid" || reader.pinnedID != 42 {
		t.Fatalf("pinned lookup = (%q, %d)", reader.pinnedUID, reader.pinnedID)
	}
	if end.RunID != "persisted-run" {
		t.Fatalf("workflow Run ID = %q", end.RunID)
	}
}
