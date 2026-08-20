// Package repo loads Agent DSL definitions from storage.
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ontofly/internal/agentdsl/model"
)

// StoreRepository persists draft, published, and archived Agent definitions in a local JSON file.
type StoreRepository struct {
	path      string
	seedPaths []string
	mu        sync.Mutex
}

type definitionStore struct {
	Records []definitionRecordJSON `json:"records"`
}

type definitionRecordJSON struct {
	RecordID    string                `json:"record_id"`
	AgentID     string                `json:"agent_id"`
	State       string                `json:"state"`
	DSLContent  model.AgentDefinition `json:"dsl_content"`
	PublishedAt *time.Time            `json:"published_at,omitempty"`
	ArchivedAt  *time.Time            `json:"archived_at,omitempty"`
}

// NewStoreRepository creates a local draft/publish store seeded from one or more
// DSL files. Every seed file becomes a draft + published record so the space
// listing has multiple agents on first run.
func NewStoreRepository(path string, seedPaths ...string) *StoreRepository {
	return &StoreRepository{
		path:      path,
		seedPaths: seedPaths,
	}
}

// Migrate eagerly loads the store and persists supported in-place schema
// migrations. cmd/api calls it during startup so migration failures fail fast.
func (r *StoreRepository) Migrate(ctx context.Context) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.loadLocked()
	return err
}

// GetDefinition returns the active published definition for runtime execution.
func (r *StoreRepository) GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	for _, record := range store.Records {
		if record.AgentID == agentID && record.State == model.DefinitionStatePublished {
			definition := record.DSLContent
			return &definition, nil
		}
	}
	return nil, fmt.Errorf("published agent definition %q not found", agentID)
}

// GetDraft returns the editable draft definition.
func (r *StoreRepository) GetDraft(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	for _, record := range store.Records {
		if record.AgentID == agentID && record.State == model.DefinitionStateDraft {
			definition := record.DSLContent
			return &definition, nil
		}
	}
	return nil, fmt.Errorf("draft agent definition %q not found", agentID)
}

// DraftExists reports whether an Agent already has an editable draft.
func (r *StoreRepository) DraftExists(ctx context.Context, agentID string) (bool, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return false, err
	}
	for _, record := range store.Records {
		if record.AgentID == agentID && record.State == model.DefinitionStateDraft {
			return true, nil
		}
	}
	return false, nil
}

// UpdateDraft overwrites the draft definition. Concurrent writes use last-writer-wins semantics.
func (r *StoreRepository) UpdateDraft(ctx context.Context, agentID string, definition model.AgentDefinition) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return err
	}
	definition.ID = agentID
	for index := range store.Records {
		if store.Records[index].AgentID == agentID && store.Records[index].State == model.DefinitionStateDraft {
			store.Records[index].DSLContent = definition
			return r.saveLocked(store)
		}
	}
	store.Records = append(store.Records, definitionRecordJSON{
		RecordID:   newRecordID("draft"),
		AgentID:    agentID,
		State:      model.DefinitionStateDraft,
		DSLContent: definition,
	})
	return r.saveLocked(store)
}

// Publish archives the current published record and creates a new published record from draft.
func (r *StoreRepository) Publish(ctx context.Context, agentID string) (*model.DefinitionRecord, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	var draft *definitionRecordJSON
	now := time.Now().UTC()
	for index := range store.Records {
		record := &store.Records[index]
		if record.AgentID != agentID {
			continue
		}
		if record.State == model.DefinitionStateDraft {
			draft = record
		}
		if record.State == model.DefinitionStatePublished {
			record.State = model.DefinitionStateArchived
			record.ArchivedAt = &now
		}
	}
	if draft == nil {
		return nil, fmt.Errorf("draft agent definition %q not found", agentID)
	}
	published := definitionRecordJSON{
		RecordID:    newRecordID("published"),
		AgentID:     agentID,
		State:       model.DefinitionStatePublished,
		DSLContent:  draft.DSLContent,
		PublishedAt: &now,
	}
	store.Records = append(store.Records, published)
	draft.DSLContent = published.DSLContent
	if err := r.saveLocked(store); err != nil {
		return nil, err
	}
	record := toModelRecord(published)
	return &record, nil
}

// ListVersions returns all definition records for an Agent.
func (r *StoreRepository) ListVersions(ctx context.Context, agentID string) ([]model.DefinitionRecord, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}
	records := []model.DefinitionRecord{}
	for _, record := range store.Records {
		if record.AgentID == agentID {
			records = append(records, toModelRecord(record))
		}
	}
	return records, nil
}

// Rollback copies an archived record back into draft.
func (r *StoreRepository) Rollback(ctx context.Context, agentID string, recordID string) error {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return err
	}
	var archived *definitionRecordJSON
	var draft *definitionRecordJSON
	for index := range store.Records {
		record := &store.Records[index]
		if record.AgentID == agentID && record.RecordID == recordID && record.State == model.DefinitionStateArchived {
			archived = record
		}
		if record.AgentID == agentID && record.State == model.DefinitionStateDraft {
			draft = record
		}
	}
	if archived == nil {
		return fmt.Errorf("archived record %q not found", recordID)
	}
	if draft == nil {
		return fmt.Errorf("draft agent definition %q not found", agentID)
	}
	draft.DSLContent = archived.DSLContent
	return r.saveLocked(store)
}

func (r *StoreRepository) loadLocked() (definitionStore, error) {
	data, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return r.seedLocked()
		}
		return definitionStore{}, fmt.Errorf("read definition store: %w", err)
	}
	var store definitionStore
	if err := json.Unmarshal(data, &store); err != nil {
		return definitionStore{}, fmt.Errorf("decode definition store: %w", err)
	}
	changed := migrateOntologyBindings(&store)
	added, err := r.appendMissingSeeds(&store)
	if err != nil {
		return definitionStore{}, err
	}
	if changed || added {
		if err := r.saveLocked(store); err != nil {
			return definitionStore{}, fmt.Errorf("persist definition store migration: %w", err)
		}
	}
	return store, nil
}

func (r *StoreRepository) appendMissingSeeds(store *definitionStore) (bool, error) {
	existing := map[string]bool{}
	for _, record := range store.Records {
		existing[record.AgentID] = true
	}
	changed := false
	now := time.Now().UTC()
	for _, seedPath := range r.seedPaths {
		if seedPath == "" {
			continue
		}
		data, err := os.ReadFile(seedPath)
		if err != nil {
			return false, fmt.Errorf("read seed definition %q: %w", seedPath, err)
		}
		var definition model.AgentDefinition
		if err := json.Unmarshal(data, &definition); err != nil {
			return false, fmt.Errorf("decode seed definition %q: %w", seedPath, err)
		}
		if definition.ID == "" {
			return false, fmt.Errorf("seed definition %q has no id", seedPath)
		}
		if existing[definition.ID] {
			continue
		}
		existing[definition.ID] = true
		store.Records = append(store.Records,
			definitionRecordJSON{
				RecordID:   newRecordID("draft"),
				AgentID:    definition.ID,
				State:      model.DefinitionStateDraft,
				DSLContent: definition,
			},
			definitionRecordJSON{
				RecordID:    newRecordID("published"),
				AgentID:     definition.ID,
				State:       model.DefinitionStatePublished,
				DSLContent:  definition,
				PublishedAt: &now,
			},
		)
		changed = true
	}
	return changed, nil
}

// migrateOntologyBindings prepares legacy default-namespace definitions for
// the standalone MCP path while retaining OntologyRef until the legacy skill
// runtime is removed. Non-default namespaces cannot be represented by the
// current OntologyBinding shape and are intentionally left unchanged.
func migrateOntologyBindings(store *definitionStore) bool {
	changed := false
	for index := range store.Records {
		definition := &store.Records[index].DSLContent
		if definition.OntologyBinding != nil || definition.OntologyRef == nil {
			continue
		}
		namespace := strings.TrimSpace(definition.OntologyRef.Namespace)
		if namespace != "" && namespace != "default" {
			continue
		}
		ontologyID := strings.TrimSpace(definition.OntologyRef.OntologyID)
		if ontologyID == "" {
			continue
		}
		definition.OntologyBinding = &model.OntologyBinding{
			OntologyID: ontologyID,
			Version:    strings.TrimSpace(definition.OntologyRef.Version),
		}
		changed = true
	}
	return changed
}

func (r *StoreRepository) seedLocked() (definitionStore, error) {
	now := time.Now().UTC()
	store := definitionStore{Records: []definitionRecordJSON{}}
	seen := map[string]bool{}

	for _, seedPath := range r.seedPaths {
		if seedPath == "" {
			continue
		}
		data, err := os.ReadFile(seedPath)
		if err != nil {
			return definitionStore{}, fmt.Errorf("read seed definition %q: %w", seedPath, err)
		}
		var definition model.AgentDefinition
		if err := json.Unmarshal(data, &definition); err != nil {
			return definitionStore{}, fmt.Errorf("decode seed definition %q: %w", seedPath, err)
		}
		if seen[definition.ID] {
			continue
		}
		seen[definition.ID] = true
		store.Records = append(store.Records,
			definitionRecordJSON{
				RecordID:   newRecordID("draft"),
				AgentID:    definition.ID,
				State:      model.DefinitionStateDraft,
				DSLContent: definition,
			},
			definitionRecordJSON{
				RecordID:    newRecordID("published"),
				AgentID:     definition.ID,
				State:       model.DefinitionStatePublished,
				DSLContent:  definition,
				PublishedAt: &now,
			},
		)
	}
	if len(store.Records) == 0 {
		return definitionStore{}, fmt.Errorf("no seed definitions configured")
	}
	migrateOntologyBindings(&store)
	if err := r.saveLocked(store); err != nil {
		return definitionStore{}, err
	}
	return store, nil
}

// ListAgents aggregates records per agent id into space-listing summaries.
func (r *StoreRepository) ListAgents(ctx context.Context) ([]model.AgentSummary, error) {
	_ = ctx
	r.mu.Lock()
	defer r.mu.Unlock()

	store, err := r.loadLocked()
	if err != nil {
		return nil, err
	}

	order := []string{}
	byID := map[string]*model.AgentSummary{}
	for _, record := range store.Records {
		summary, ok := byID[record.AgentID]
		if !ok {
			summary = &model.AgentSummary{AgentID: record.AgentID}
			byID[record.AgentID] = summary
			order = append(order, record.AgentID)
		}
		switch record.State {
		case model.DefinitionStateDraft:
			summary.HasDraft = true
			// Node counts come from the draft (the editable current shape).
			summary.NodeCount = len(record.DSLContent.Nodes)
			summary.AgentNodeCount = countAgentNodes(record.DSLContent)
		case model.DefinitionStatePublished:
			summary.HasPublished = true
			summary.PublishedAt = record.PublishedAt
		}
	}

	summaries := make([]model.AgentSummary, 0, len(order))
	for _, id := range order {
		summary := byID[id]
		summary.State = model.DefinitionStateDraft
		if summary.HasPublished {
			summary.State = model.DefinitionStatePublished
		}
		summaries = append(summaries, *summary)
	}
	return summaries, nil
}

func countAgentNodes(definition model.AgentDefinition) int {
	count := 0
	for _, node := range definition.Nodes {
		if node.Type == model.NodeTypeAgent {
			count++
		}
	}
	return count
}

func (r *StoreRepository) saveLocked(store definitionStore) error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return fmt.Errorf("create definition store dir: %w", err)
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("encode definition store: %w", err)
	}
	if err := os.WriteFile(r.path, data, 0o644); err != nil {
		return fmt.Errorf("write definition store: %w", err)
	}
	return nil
}

func toModelRecord(record definitionRecordJSON) model.DefinitionRecord {
	return model.DefinitionRecord{
		RecordID:    record.RecordID,
		AgentID:     record.AgentID,
		State:       record.State,
		DSLContent:  record.DSLContent,
		PublishedAt: record.PublishedAt,
		ArchivedAt:  record.ArchivedAt,
	}
}

func newRecordID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UTC().UnixNano())
}
