// Package repo persists ontology registry records.
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"ontofly/internal/ontology/model"
)

// FileRepository stores ontology registry rows in one atomic JSON document.
type FileRepository struct {
	path string
	mu   sync.Mutex
}

type storeFile struct {
	Records []model.Record `json:"records"`
}

// NewFileRepository creates a file-backed ontology registry.
func NewFileRepository(path string) *FileRepository {
	return &FileRepository{path: path}
}

func (r *FileRepository) Put(ctx context.Context, record model.Record) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	store, err := r.loadLocked()
	if err != nil {
		return err
	}
	replaced := false
	for index := range store.Records {
		if sameKey(store.Records[index], record.Namespace, record.OntologyID, record.Version) {
			store.Records[index] = record
			replaced = true
			break
		}
	}
	if !replaced {
		store.Records = append(store.Records, record)
	}
	return r.saveLocked(store)
}

func (r *FileRepository) Get(ctx context.Context, namespace, ontologyID, version string) (*model.Record, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	for _, record := range store.Records {
		if sameKey(record, namespace, ontologyID, version) {
			copy := record
			return &copy, nil
		}
	}
	return nil, fmt.Errorf("ontology %q version %q not found in namespace %q", ontologyID, version, namespace)
}

func (r *FileRepository) List(ctx context.Context, namespace string) ([]model.Record, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	result := []model.Record{}
	for _, record := range store.Records {
		if namespace == "" || record.Namespace == namespace {
			result = append(result, record)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].UpdatedAt.Equal(result[j].UpdatedAt) {
			return result[i].OntologyID < result[j].OntologyID
		}
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})
	return result, nil
}

func sameKey(record model.Record, namespace, ontologyID, version string) bool {
	return record.Namespace == namespace && record.OntologyID == ontologyID && record.Version == version
}

func (r *FileRepository) loadLocked() (storeFile, error) {
	data, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return storeFile{Records: []model.Record{}}, nil
		}
		return storeFile{}, fmt.Errorf("read ontology registry: %w", err)
	}
	var store storeFile
	if err := json.Unmarshal(data, &store); err != nil {
		return storeFile{}, fmt.Errorf("decode ontology registry: %w", err)
	}
	return store, nil
}

func (r *FileRepository) saveLocked(store storeFile) error {
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ontology registry: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return fmt.Errorf("create ontology registry directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(r.path), ".ontology-registry-*.json")
	if err != nil {
		return fmt.Errorf("create ontology registry temp file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write ontology registry: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close ontology registry: %w", err)
	}
	if err := os.Rename(temporaryPath, r.path); err != nil {
		return fmt.Errorf("replace ontology registry: %w", err)
	}
	return nil
}
