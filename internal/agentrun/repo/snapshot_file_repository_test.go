package repo

import (
	"context"
	"path/filepath"
	"testing"

	"ontofly/internal/agentrun/model"
)

func TestSnapshotFileRepositorySurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshots.json")
	snapshot := model.RunSnapshot{
		RunID:            "run-a",
		AgentID:          "demo-agent",
		DefinitionSource: model.DefinitionSourceDraft,
		SessionID:        "session-a",
		State:            model.RunStateWaitingHuman,
		SuspendedNode:    "agent",
		Input:            "hello",
		HumanPrompt:      "approve?",
		Messages: []model.SnapshotMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", ReasoningContent: "need approval", ToolCallID: "call-1", ToolName: "human_handoff", ToolArguments: map[string]any{"prompt": "approve?"}},
		},
		PendingTool: model.SnapshotToolCall{Name: "human_handoff"},
		Outputs: map[string]any{
			"code": map[string]any{"tags": []any{"vip", "active"}, "profile": map[string]any{"name": "Alice"}},
		},
		SkippedNodes: []string{"else_branch"},
		RouteHandles: map[string]string{"route": "qualified"},
	}

	repo := NewSnapshotFileRepository(path)
	if err := repo.Save(context.Background(), snapshot); err != nil {
		t.Fatalf("Save returned error: %v", err)
	}

	// A fresh repository over the same file simulates a process restart.
	reopened := NewSnapshotFileRepository(path)
	loaded, err := reopened.Get(context.Background(), "run-a")
	if err != nil {
		t.Fatalf("Get returned error: %v", err)
	}
	if loaded.State != model.RunStateWaitingHuman || loaded.SuspendedNode != "agent" {
		t.Fatalf("loaded snapshot = %#v, want waiting_human at agent", loaded)
	}
	if loaded.DefinitionSource != model.DefinitionSourceDraft {
		t.Fatalf("definition source = %q, want draft", loaded.DefinitionSource)
	}
	if loaded.HumanPrompt != "approve?" || len(loaded.Messages) != 2 {
		t.Fatalf("loaded snapshot lost fields: %#v", loaded)
	}
	toolMessage := loaded.Messages[1]
	if toolMessage.ReasoningContent != "need approval" || toolMessage.ToolArguments["prompt"] != "approve?" {
		t.Fatalf("loaded snapshot lost tool round-trip fields: %#v", toolMessage)
	}
	codeOutput, ok := loaded.Outputs["code"].(map[string]any)
	if !ok || len(codeOutput["tags"].([]any)) != 2 || loaded.RouteHandles["route"] != "qualified" {
		t.Fatalf("loaded snapshot lost structured workflow context: %#v", loaded)
	}

	if err := reopened.Delete(context.Background(), "run-a"); err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	if _, err := reopened.Get(context.Background(), "run-a"); err == nil {
		t.Fatalf("Get after delete should fail")
	}
}
