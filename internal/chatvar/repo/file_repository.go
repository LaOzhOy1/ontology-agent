// Package repo implements conversation variable persistence.
package repo

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ontofly/internal/chatvar/model"
)

// FileRepository persists conversation variables as JSON lines for local
// development. Each write appends a line; the latest line for a
// (session, name) pair wins on read, giving last-write-wins semantics without
// rewriting the file.
type FileRepository struct {
	path string
	mu   sync.Mutex
}

// NewFileRepository creates a local conversation variable repository.
func NewFileRepository(path string) *FileRepository {
	return &FileRepository{path: path}
}

// List returns the current value of every variable for one session.
func (r *FileRepository) List(ctx context.Context, sessionID string) ([]model.ChatVariable, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.listLocked(sessionID)
}

func (r *FileRepository) listLocked(sessionID string) ([]model.ChatVariable, error) {
	file, err := os.Open(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []model.ChatVariable{}, nil
		}
		return nil, fmt.Errorf("open chat variable store: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			_ = closeErr
		}
	}()

	latest := map[string]model.ChatVariable{}
	order := []string{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var variable model.ChatVariable
		if err := json.Unmarshal(scanner.Bytes(), &variable); err != nil {
			return nil, fmt.Errorf("decode chat variable: %w", err)
		}
		if variable.SessionID != sessionID {
			continue
		}
		if _, seen := latest[variable.Name]; !seen {
			order = append(order, variable.Name)
		}
		latest[variable.Name] = variable
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan chat variable store: %w", err)
	}
	result := make([]model.ChatVariable, 0, len(order))
	for _, name := range order {
		result = append(result, latest[name])
	}
	return result, nil
}

// Upsert stores or overwrites one conversation variable.
func (r *FileRepository) Upsert(ctx context.Context, variable model.ChatVariable) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.appendLocked(variable)
}

// Replace overwrites the full variable set for one session in a single append
// batch. Used by the workflow executor to flush run-end state.
func (r *FileRepository) Replace(ctx context.Context, sessionID string, variables []model.ChatVariable) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, variable := range variables {
		variable.SessionID = sessionID
		if err := r.appendLocked(variable); err != nil {
			return err
		}
	}
	return nil
}

func (r *FileRepository) appendLocked(variable model.ChatVariable) error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return fmt.Errorf("create chat variable store dir: %w", err)
	}
	variable.UpdatedAt = time.Now().UTC()
	file, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open chat variable store: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			_ = closeErr
		}
	}()
	data, err := json.Marshal(variable)
	if err != nil {
		return fmt.Errorf("encode chat variable: %w", err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write chat variable: %w", err)
	}
	return nil
}
