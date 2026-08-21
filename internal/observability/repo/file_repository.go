// Package repo implements execution trace persistence.
package repo

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"ontofly/internal/observability/model"
)

// FileRepository persists trace events as JSON lines for local development.
type FileRepository struct {
	path string
	mu   sync.Mutex
}

// NewFileRepository creates a local trace repository.
func NewFileRepository(path string) *FileRepository {
	return &FileRepository{
		path: path,
	}
}

// RecordEvent appends one trace event.
func (r *FileRepository) RecordEvent(ctx context.Context, event model.Event) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return fmt.Errorf("create trace dir: %w", err)
	}
	file, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open trace store: %w", err)
	}
	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode trace event: %w", err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write trace event: %w", err)
	}
	return nil
}

// ListTrace returns all events for one run.
func (r *FileRepository) ListTrace(ctx context.Context, runID, _ string) ([]model.Event, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	events, err := r.listEventsLocked()
	if err != nil {
		return nil, err
	}
	result := make([]model.Event, 0)
	for _, event := range events {
		if event.RunID == runID {
			result = append(result, event)
		}
	}
	return result, nil
}

// ListEvents returns all persisted events so the service can build run-level
// projections and apply filters consistently across repository implementations.
func (r *FileRepository) ListEvents(ctx context.Context, _ string) ([]model.Event, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.listEventsLocked()
}

func (r *FileRepository) listEventsLocked() ([]model.Event, error) {

	file, err := os.Open(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.Event{}, nil
		}
		return nil, fmt.Errorf("open trace store: %w", err)
	}
	defer func() {
		closeErr := file.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	events := []model.Event{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		var event model.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return nil, fmt.Errorf("decode trace event: %w", err)
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan trace store: %w", err)
	}
	return events, nil
}
