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
		RunID:         "run-a",
		AgentID:       "demo-agent",
		SessionID:     "session-a",
		State:         model.RunStateWaitingHuman,
		SuspendedNode: "agent",
		Input:         "hello",
		HumanPrompt:   "approve?",
		Messages: []model.SnapshotMessage{
			{Role: "user", Content: "hello"},
		},
		PendingTool: model.SnapshotToolCall{Name: "human_handoff"},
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
	if loaded.HumanPrompt != "approve?" || len(loaded.Messages) != 1 {
		t.Fatalf("loaded snapshot lost fields: %#v", loaded)
	}

	if err := reopened.Delete(context.Background(), "run-a"); err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	if _, err := reopened.Get(context.Background(), "run-a"); err == nil {
		t.Fatalf("Get after delete should fail")
	}
}
