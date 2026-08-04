package repo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"ontofly/internal/observability/model"
)

func TestFileRepositoryRecordsAndListsTrace(t *testing.T) {
	repo := NewFileRepository(filepath.Join(t.TempDir(), "trace.jsonl"))
	ctx := context.Background()

	if err := repo.RecordEvent(ctx, model.Event{
		RunID:     "run-a",
		NodeID:    "trigger",
		NodeType:  "trigger",
		Status:    model.EventStatusStarted,
		Timestamp: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("RecordEvent returned error: %v", err)
	}
	if err := repo.RecordEvent(ctx, model.Event{
		RunID:     "run-b",
		NodeID:    "trigger",
		NodeType:  "trigger",
		Status:    model.EventStatusStarted,
		Timestamp: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("RecordEvent returned error: %v", err)
	}
	if err := repo.RecordEvent(ctx, model.Event{
		RunID:     "run-a",
		NodeID:    "end",
		NodeType:  "end",
		Status:    model.EventStatusCompleted,
		Timestamp: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("RecordEvent returned error: %v", err)
	}

	events, err := repo.ListTrace(ctx, "run-a")
	if err != nil {
		t.Fatalf("ListTrace returned error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2", len(events))
	}
	if events[0].NodeID != "trigger" || events[1].NodeID != "end" {
		t.Fatalf("events = %#v, want trigger then end", events)
	}
}
