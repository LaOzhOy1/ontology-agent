// Package service coordinates execution trace operations.
package service

import (
	"context"
	"fmt"
	"strings"

	"ontofly/internal/observability/dto"
	"ontofly/internal/observability/model"
)

// TraceRepository persists and queries node-level trace events.
type TraceRepository interface {
	RecordEvent(ctx context.Context, event model.Event) error
	ListTrace(ctx context.Context, runID string) ([]model.Event, error)
}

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
	if err := s.repo.RecordEvent(ctx, event); err != nil {
		return fmt.Errorf("record trace event: %w", err)
	}
	return nil
}

// ListTrace returns all events for one run.
func (s *Service) ListTrace(ctx context.Context, runID string) ([]dto.TraceEvent, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, fmt.Errorf("run_id is required")
	}
	events, err := s.repo.ListTrace(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list trace events: %w", err)
	}
	result := make([]dto.TraceEvent, 0, len(events))
	for _, event := range events {
		result = append(result, dto.TraceEvent{
			RunID:      event.RunID,
			NodeID:     event.NodeID,
			NodeType:   event.NodeType,
			Status:     event.Status,
			Timestamp:  event.Timestamp,
			Input:      event.Input,
			Output:     event.Output,
			Process:    event.Process,
			Error:      event.Error,
			DurationMS: event.DurationMS,
		})
	}
	return result, nil
}
