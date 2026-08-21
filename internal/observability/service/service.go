// Package service coordinates execution trace operations.
package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"ontofly/internal/observability/dto"
	"ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
)

// TraceRepository persists and queries node-level trace events.
type TraceRepository interface {
	RecordEvent(ctx context.Context, event model.Event) error
	ListTrace(ctx context.Context, runID, organizationID string) ([]model.Event, error)
	ListEvents(ctx context.Context, organizationID string) ([]model.Event, error)
}

// ErrRunNotFound is returned when a requested run has no persisted events.
var ErrRunNotFound = errors.New("run not found")

// Service records and reads execution traces.
type Service struct {
	repo TraceRepository
}

// New creates an observability service.
func New(repo TraceRepository) *Service {
	return &Service{
		repo: repo,
	}
}

// RecordEvent stores one runtime event.
func (s *Service) RecordEvent(ctx context.Context, event model.Event) error {
	if strings.TrimSpace(event.RunID) == "" {
		return fmt.Errorf("run_id is required")
	}
	if strings.TrimSpace(event.NodeID) == "" {
		return fmt.Errorf("node_id is required")
	}
	if event.Status == "" {
		return fmt.Errorf("status is required")
	}
	if scope, ok := tenancy.RunScopeFromContext(ctx); ok {
		event.OrganizationID = scope.OrganizationID
		event.UserID = scope.UserID
		event.ConversationType = scope.ConversationType
		event.ConversationID = scope.ConversationID
		event.AgentUID = scope.AgentUID
		if event.RunID == "" {
			event.RunID = scope.RunID
		}
	}
	if err := s.repo.RecordEvent(ctx, event); err != nil {
		return fmt.Errorf("record trace event: %w", err)
	}
	return nil
}

// ListTrace returns all events for one run.
func (s *Service) ListTrace(ctx context.Context, runID, organizationID string) ([]dto.TraceEvent, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, fmt.Errorf("run_id is required")
	}
	events, err := s.repo.ListTrace(ctx, runID, strings.TrimSpace(organizationID))
	if err != nil {
		return nil, fmt.Errorf("list trace events: %w", err)
	}
	result := make([]dto.TraceEvent, 0, len(events))
	for _, event := range events {
		result = append(result, traceEventDTO(event))
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Timestamp.Before(result[j].Timestamp) })
	return result, nil
}

// ListRuns returns a filtered, newest-first page of run log summaries.
func (s *Service) ListRuns(ctx context.Context, query dto.RunQuery) (dto.RunList, error) {
	events, err := s.repo.ListEvents(ctx, strings.TrimSpace(query.OrganizationID))
	if err != nil {
		return dto.RunList{}, fmt.Errorf("list trace events: %w", err)
	}
	page, pageSize := normalizePagination(query.Page, query.PageSize)
	grouped := groupEvents(events)
	runs := make([]dto.RunSummary, 0, len(grouped))
	for _, runEvents := range grouped {
		summary := summarizeRun(runEvents)
		if matchesRunQuery(summary, runEvents, query) {
			runs = append(runs, summary)
		}
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].StartedAt.Equal(runs[j].StartedAt) {
			return runs[i].RunID > runs[j].RunID
		}
		return runs[i].StartedAt.After(runs[j].StartedAt)
	})
	total := len(runs)
	start := min((page-1)*pageSize, total)
	end := min(start+pageSize, total)
	return dto.RunList{Runs: runs[start:end], Total: total, Page: page, PageSize: pageSize}, nil
}

// GetRun returns one run summary and the complete ordered node trace.
func (s *Service) GetRun(ctx context.Context, runID, organizationID string) (*dto.RunDetail, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, fmt.Errorf("run_id is required")
	}
	events, err := s.repo.ListTrace(ctx, runID, strings.TrimSpace(organizationID))
	if err != nil {
		return nil, fmt.Errorf("list trace events: %w", err)
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrRunNotFound, runID)
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Timestamp.Before(events[j].Timestamp) })
	trace := make([]dto.TraceEvent, 0, len(events))
	for _, event := range events {
		trace = append(trace, traceEventDTO(event))
	}
	return &dto.RunDetail{Run: summarizeRun(events), Events: trace}, nil
}

func traceEventDTO(event model.Event) dto.TraceEvent {
	return dto.TraceEvent{
		RunID: event.RunID, OrganizationID: event.OrganizationID, UserID: event.UserID,
		ConversationType: event.ConversationType, ConversationID: event.ConversationID,
		AgentID: event.AgentID, AgentUID: event.AgentUID, NodeID: event.NodeID, NodeType: event.NodeType,
		Status: event.Status, Timestamp: event.Timestamp, Input: event.Input, Output: event.Output,
		Process: event.Process, Error: event.Error, DurationMS: event.DurationMS,
	}
}

func normalizePagination(page int, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}

func groupEvents(events []model.Event) map[string][]model.Event {
	grouped := make(map[string][]model.Event)
	for _, event := range events {
		if strings.TrimSpace(event.RunID) == "" {
			continue
		}
		grouped[event.RunID] = append(grouped[event.RunID], event)
	}
	return grouped
}

func summarizeRun(events []model.Event) dto.RunSummary {
	ordered := append([]model.Event(nil), events...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Timestamp.Before(ordered[j].Timestamp) })
	first, last := ordered[0], ordered[len(ordered)-1]
	summary := dto.RunSummary{
		RunID: first.RunID, OrganizationID: first.OrganizationID, UserID: first.UserID,
		ConversationType: first.ConversationType, ConversationID: first.ConversationID,
		AgentID: first.AgentID, AgentUID: first.AgentUID,
		StartedAt: first.Timestamp, UpdatedAt: last.Timestamp,
		DurationMS: max(0, last.Timestamp.Sub(first.Timestamp).Milliseconds()),
	}
	nodeStatuses := make(map[string]model.EventStatus)
	nodes := make(map[string]struct{})
	for _, event := range ordered {
		if summary.AgentID == "" && event.AgentID != "" {
			summary.AgentID = event.AgentID
		}
		if summary.AgentUID == "" && event.AgentUID != "" {
			summary.AgentUID = event.AgentUID
		}
		if event.NodeID != "" {
			nodes[event.NodeID] = struct{}{}
			nodeStatuses[event.NodeID] = event.Status
		}
		if summary.Input == nil && event.Input != nil {
			summary.Input = event.Input
		}
		if event.Output != nil {
			summary.Output = event.Output
		}
	}
	summary.NodeCount = len(nodes)
	summary.Status = aggregateRunStatus(nodeStatuses)
	if summary.Status == "failed" {
		for index := len(ordered) - 1; index >= 0; index-- {
			event := ordered[index]
			if event.Status == model.EventStatusFailed && nodeStatuses[event.NodeID] == model.EventStatusFailed {
				summary.FailedNodeID = event.NodeID
				break
			}
		}
	}
	if summary.Status == "completed" || summary.Status == "failed" {
		finishedAt := summary.UpdatedAt
		summary.FinishedAt = &finishedAt
	}
	return summary
}

func aggregateRunStatus(statuses map[string]model.EventStatus) string {
	result := "completed"
	for _, status := range statuses {
		switch status {
		case model.EventStatusFailed:
			return "failed"
		case model.EventStatusWaitingHuman:
			result = "waiting_human"
		case model.EventStatusStarted:
			if result != "waiting_human" {
				result = "running"
			}
		}
	}
	return result
}

func matchesRunQuery(summary dto.RunSummary, events []model.Event, query dto.RunQuery) bool {
	if agentID := strings.TrimSpace(query.AgentID); agentID != "" && summary.AgentID != agentID {
		return false
	}
	if runID := strings.ToLower(strings.TrimSpace(query.RunID)); runID != "" && !strings.Contains(strings.ToLower(summary.RunID), runID) {
		return false
	}
	if status := strings.TrimSpace(query.Status); status != "" && status != "all" && summary.Status != status {
		return false
	}
	if query.StartAt != nil && summary.StartedAt.Before(*query.StartAt) {
		return false
	}
	if query.EndAt != nil && summary.StartedAt.After(*query.EndAt) {
		return false
	}
	if nodeID := strings.TrimSpace(query.NodeID); nodeID != "" {
		for _, event := range events {
			if event.NodeID == nodeID {
				return true
			}
		}
		return false
	}
	return true
}
