package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"ontofly/internal/observability/dto"
	"ontofly/internal/observability/model"
)

func TestListRunsAggregatesFiltersAndPaginates(t *testing.T) {
	base := time.Date(2026, 8, 5, 8, 0, 0, 0, time.UTC)
	repo := &memoryTraceRepository{events: []model.Event{
		{RunID: "run-success", AgentID: "agent-a", NodeID: "trigger", NodeType: "trigger", Status: model.EventStatusStarted, Timestamp: base, Input: "hello"},
		{RunID: "run-success", AgentID: "agent-a", NodeID: "trigger", NodeType: "trigger", Status: model.EventStatusCompleted, Timestamp: base.Add(10 * time.Millisecond), Output: "hello", DurationMS: 10},
		{RunID: "run-success", AgentID: "agent-a", NodeID: "end", NodeType: "end", Status: model.EventStatusStarted, Timestamp: base.Add(20 * time.Millisecond), Input: "hello"},
		{RunID: "run-success", AgentID: "agent-a", NodeID: "end", NodeType: "end", Status: model.EventStatusCompleted, Timestamp: base.Add(50 * time.Millisecond), Output: map[string]any{"answer": "ok"}, DurationMS: 30},
		{RunID: "run-failed", AgentID: "agent-b", NodeID: "agent", NodeType: "agent", Status: model.EventStatusStarted, Timestamp: base.Add(time.Hour)},
		{RunID: "run-failed", AgentID: "agent-b", NodeID: "agent", NodeType: "agent", Status: model.EventStatusFailed, Timestamp: base.Add(time.Hour + 25*time.Millisecond), Error: "boom", DurationMS: 25},
	}}
	service := New(repo)

	result, err := service.ListRuns(context.Background(), dto.RunQuery{AgentID: "agent-a", Status: "completed", NodeID: "end", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("ListRuns returned error: %v", err)
	}
	if result.Total != 1 || len(result.Runs) != 1 {
		t.Fatalf("result = %#v, want one matching run", result)
	}
	run := result.Runs[0]
	if run.RunID != "run-success" || run.Status != "completed" || run.NodeCount != 2 || run.DurationMS != 50 {
		t.Fatalf("run summary = %#v", run)
	}
	if run.FinishedAt == nil || run.FailedNodeID != "" {
		t.Fatalf("completed run terminal fields = %#v", run)
	}

	newest, err := service.ListRuns(context.Background(), dto.RunQuery{PageSize: 1})
	if err != nil {
		t.Fatalf("ListRuns newest returned error: %v", err)
	}
	if newest.Total != 2 || len(newest.Runs) != 1 || newest.Runs[0].RunID != "run-failed" {
		t.Fatalf("newest page = %#v", newest)
	}
}

func TestGetRunReturnsOrderedDetailAndNotFound(t *testing.T) {
	base := time.Date(2026, 8, 5, 8, 0, 0, 0, time.UTC)
	service := New(&memoryTraceRepository{events: []model.Event{
		{RunID: "run-a", NodeID: "end", Status: model.EventStatusCompleted, Timestamp: base.Add(time.Second)},
		{RunID: "run-a", NodeID: "trigger", Status: model.EventStatusStarted, Timestamp: base},
	}})
	detail, err := service.GetRun(context.Background(), "run-a", "")
	if err != nil {
		t.Fatalf("GetRun returned error: %v", err)
	}
	if len(detail.Events) != 2 || detail.Events[0].NodeID != "trigger" || detail.Events[1].NodeID != "end" {
		t.Fatalf("ordered events = %#v", detail.Events)
	}
	if _, err := service.GetRun(context.Background(), "missing", ""); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("missing error = %v, want ErrRunNotFound", err)
	}
}

func TestSummarizeRunUsesLatestNodeStatusAfterRetry(t *testing.T) {
	base := time.Date(2026, 8, 5, 8, 0, 0, 0, time.UTC)
	summary := summarizeRun([]model.Event{
		{RunID: "run-retry", NodeID: "agent", Status: model.EventStatusStarted, Timestamp: base},
		{RunID: "run-retry", NodeID: "agent", Status: model.EventStatusFailed, Timestamp: base.Add(time.Second)},
		{RunID: "run-retry", NodeID: "agent", Status: model.EventStatusStarted, Timestamp: base.Add(2 * time.Second)},
		{RunID: "run-retry", NodeID: "agent", Status: model.EventStatusCompleted, Timestamp: base.Add(3 * time.Second)},
	})
	if summary.Status != "completed" || summary.FailedNodeID != "" {
		t.Fatalf("summary = %#v, want completed retry without failed_node_id", summary)
	}
}

type memoryTraceRepository struct {
	events []model.Event
}

func (r *memoryTraceRepository) RecordEvent(_ context.Context, event model.Event) error {
	r.events = append(r.events, event)
	return nil
}

func (r *memoryTraceRepository) ListTrace(_ context.Context, runID, _ string) ([]model.Event, error) {
	result := []model.Event{}
	for _, event := range r.events {
		if event.RunID == runID {
			result = append(result, event)
		}
	}
	return result, nil
}

func (r *memoryTraceRepository) ListEvents(_ context.Context, _ string) ([]model.Event, error) {
	return append([]model.Event(nil), r.events...), nil
}
