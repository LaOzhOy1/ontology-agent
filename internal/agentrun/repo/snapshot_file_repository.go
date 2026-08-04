// Package repo persists Agent run snapshots for HITL suspend/resume.
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"ontofly/internal/agentrun/model"
)

// SnapshotFileRepository persists HITL run snapshots in a local JSON file so a
// suspended run survives a process restart.
type SnapshotFileRepository struct {
	path string
	mu   sync.Mutex
}

type snapshotStore struct {
	Snapshots map[string]model.RunSnapshot `json:"snapshots"`
}

// NewSnapshotFileRepository creates a local run-snapshot repository.
func NewSnapshotFileRepository(path string) *SnapshotFileRepository {
	return &SnapshotFileRepository{path: path}
}

// Save persists one run snapshot keyed by run id, overwriting any prior state.
func (r *SnapshotFileRepository) Save(ctx context.Context, snapshot model.RunSnapshot) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return err
	}
	store.Snapshots[snapshot.RunID] = snapshot
	return r.saveLocked(store)
}

// Get returns the snapshot for one run id.
func (r *SnapshotFileRepository) Get(ctx context.Context, runID string) (*model.RunSnapshot, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	snapshot, ok := store.Snapshots[runID]
	if !ok {
		return nil, fmt.Errorf("run snapshot %q not found", runID)
	}
	return &snapshot, nil
}

// Delete removes a snapshot once its run reaches a terminal state.
func (r *SnapshotFileRepository) Delete(ctx context.Context, runID string) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return err
	}
	delete(store.Snapshots, runID)
	return r.saveLocked(store)
}

func (r *SnapshotFileRepository) loadLocked() (snapshotStore, error) {
	data, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return snapshotStore{Snapshots: map[string]model.RunSnapshot{}}, nil
		}
		return snapshotStore{}, fmt.Errorf("read snapshot store: %w", err)
	}
	var store snapshotStore
	if err := json.Unmarshal(data, &store); err != nil {
		return snapshotStore{}, fmt.Errorf("decode snapshot store: %w", err)
	}
	if store.Snapshots == nil {
		store.Snapshots = map[string]model.RunSnapshot{}
	}
	return store, nil
}

func (r *SnapshotFileRepository) saveLocked(store snapshotStore) error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return fmt.Errorf("create snapshot store dir: %w", err)
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("encode snapshot store: %w", err)
	}
	if err := os.WriteFile(r.path, data, 0o644); err != nil {
		return fmt.Errorf("write snapshot store: %w", err)
	}
	return nil
}
