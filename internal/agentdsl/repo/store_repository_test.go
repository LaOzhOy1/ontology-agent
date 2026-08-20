package repo

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ontofly/internal/agentdsl/model"
)

func TestStoreRepositoryPublishAndRollback(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(dir, "seed.json")
	storePath := filepath.Join(dir, "store.json")
	if err := os.WriteFile(seedPath, mustDefinitionJSON(t, "demo-agent", "first prompt"), 0o644); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}
	repo := NewStoreRepository(storePath, seedPath)
	ctx := context.Background()
	exists, err := repo.DraftExists(ctx, "demo-agent")
	if err != nil || !exists {
		t.Fatalf("DraftExists(demo-agent) = %v, %v; want true, nil", exists, err)
	}
	exists, err = repo.DraftExists(ctx, "missing-agent")
	if err != nil || exists {
		t.Fatalf("DraftExists(missing-agent) = %v, %v; want false, nil", exists, err)
	}

	published, err := repo.GetDefinition(ctx, "demo-agent")
	if err != nil {
		t.Fatalf("GetDefinition returned error: %v", err)
	}
	if published.Nodes[1].AgentConfig.SystemPrompt != "first prompt" {
		t.Fatalf("published prompt = %q, want first prompt", published.Nodes[1].AgentConfig.SystemPrompt)
	}

	draft := *published
	draft.Nodes[1].AgentConfig.SystemPrompt = "second prompt"
	if err := repo.UpdateDraft(ctx, "demo-agent", draft); err != nil {
		t.Fatalf("UpdateDraft returned error: %v", err)
	}
	if _, err := repo.Publish(ctx, "demo-agent"); err != nil {
		t.Fatalf("Publish returned error: %v", err)
	}

	records, err := repo.ListVersions(ctx, "demo-agent")
	if err != nil {
		t.Fatalf("ListVersions returned error: %v", err)
	}
	var archivedID string
	for _, record := range records {
		if record.State == model.DefinitionStateArchived {
			archivedID = record.RecordID
		}
	}
	if archivedID == "" {
		t.Fatal("archived record not found")
	}

	if err := repo.Rollback(ctx, "demo-agent", archivedID); err != nil {
		t.Fatalf("Rollback returned error: %v", err)
	}
	rolledBack, err := repo.GetDraft(ctx, "demo-agent")
	if err != nil {
		t.Fatalf("GetDraft returned error: %v", err)
	}
	if rolledBack.Nodes[1].AgentConfig.SystemPrompt != "first prompt" {
		t.Fatalf("rolled back prompt = %q, want first prompt", rolledBack.Nodes[1].AgentConfig.SystemPrompt)
	}

	recordsAfterRollback, err := repo.ListVersions(ctx, "demo-agent")
	if err != nil {
		t.Fatalf("ListVersions returned error: %v", err)
	}
	if len(recordsAfterRollback) != len(records) {
		t.Fatalf("record count after rollback = %d, want %d", len(recordsAfterRollback), len(records))
	}
}

func TestStoreRepositoryMigratesLegacyOntologyReference(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	store := definitionStore{Records: []definitionRecordJSON{{
		RecordID: "draft-1", AgentID: "legacy", State: model.DefinitionStateDraft,
		DSLContent: model.AgentDefinition{
			ID: "legacy",
			OntologyRef: &model.OntologyReference{
				Namespace: "default", OntologyID: "enterprise", Version: "2",
			},
		},
	}}}
	data, err := json.Marshal(store)
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}
	if err := os.WriteFile(storePath, data, 0o644); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	repository := NewStoreRepository(storePath)
	if err := repository.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate returned error: %v", err)
	}
	definition, err := repository.GetDraft(context.Background(), "legacy")
	if err != nil {
		t.Fatalf("GetDraft returned error: %v", err)
	}
	if definition.OntologyBinding == nil ||
		definition.OntologyBinding.OntologyID != "enterprise" ||
		definition.OntologyBinding.Version != "2" {
		t.Fatalf("ontology_binding = %#v", definition.OntologyBinding)
	}
	if definition.OntologyRef == nil {
		t.Fatal("legacy ontology_ref must remain during the transition")
	}

	persisted, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !strings.Contains(string(persisted), `"ontology_binding"`) {
		t.Fatalf("migration was not persisted: %s", persisted)
	}
}

func TestStoreRepositoryDoesNotMigrateNonDefaultNamespace(t *testing.T) {
	store := definitionStore{Records: []definitionRecordJSON{{
		DSLContent: model.AgentDefinition{OntologyRef: &model.OntologyReference{
			Namespace: "tenant-a", OntologyID: "enterprise", Version: "1",
		}},
	}}}
	if migrateOntologyBindings(&store) {
		t.Fatal("non-default namespace was migrated lossily")
	}
	if store.Records[0].DSLContent.OntologyBinding != nil {
		t.Fatalf("ontology_binding = %#v", store.Records[0].DSLContent.OntologyBinding)
	}
}

func TestStoreRepositoryMigratesLegacySeed(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(dir, "seed.json")
	storePath := filepath.Join(dir, "store.json")
	definition := model.AgentDefinition{
		ID: "legacy-seed",
		OntologyRef: &model.OntologyReference{
			OntologyID: "enterprise", Version: "1",
		},
	}
	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}
	if err := os.WriteFile(seedPath, data, 0o644); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	repository := NewStoreRepository(storePath, seedPath)
	if err := repository.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate returned error: %v", err)
	}
	draft, err := repository.GetDraft(context.Background(), "legacy-seed")
	if err != nil {
		t.Fatalf("GetDraft returned error: %v", err)
	}
	if draft.OntologyBinding == nil || draft.OntologyBinding.OntologyID != "enterprise" {
		t.Fatalf("ontology_binding = %#v", draft.OntologyBinding)
	}
}

func TestStoreRepositoryAddsOnlyMissingSeeds(t *testing.T) {
	dir := t.TempDir()
	firstSeed := filepath.Join(dir, "first.json")
	secondSeed := filepath.Join(dir, "second.json")
	storePath := filepath.Join(dir, "store.json")
	if err := os.WriteFile(firstSeed, mustDefinitionJSON(t, "first-agent", "original"), 0o644); err != nil {
		t.Fatal(err)
	}
	repository := NewStoreRepository(storePath, firstSeed)
	if err := repository.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	draft, err := repository.GetDraft(context.Background(), "first-agent")
	if err != nil {
		t.Fatal(err)
	}
	draft.Nodes[1].AgentConfig.SystemPrompt = "user edit"
	if err := repository.UpdateDraft(context.Background(), "first-agent", *draft); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondSeed, mustDefinitionJSON(t, "second-agent", "new seed"), 0o644); err != nil {
		t.Fatal(err)
	}

	repository = NewStoreRepository(storePath, firstSeed, secondSeed)
	if err := repository.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	preserved, err := repository.GetDraft(context.Background(), "first-agent")
	if err != nil {
		t.Fatal(err)
	}
	if preserved.Nodes[1].AgentConfig.SystemPrompt != "user edit" {
		t.Fatalf("existing draft was overwritten: %q", preserved.Nodes[1].AgentConfig.SystemPrompt)
	}
	added, err := repository.GetDefinition(context.Background(), "second-agent")
	if err != nil {
		t.Fatal(err)
	}
	if added.Nodes[1].AgentConfig.SystemPrompt != "new seed" {
		t.Fatalf("new seed prompt = %q", added.Nodes[1].AgentConfig.SystemPrompt)
	}
}

func mustDefinitionJSON(t *testing.T, agentID string, prompt string) []byte {
	t.Helper()
	definition := model.AgentDefinition{
		ID: agentID,
		Nodes: []model.Node{
			{
				ID:   "trigger",
				Type: model.NodeTypeTrigger,
			},
			{
				ID:   "agent",
				Type: model.NodeTypeAgent,
				AgentConfig: &model.AgentConfig{
					Provider:     "anthropic",
					ModelID:      "claude-3-5-sonnet-latest",
					SystemPrompt: prompt,
					Temperature:  0.2,
				},
			},
			{
				ID:   "end",
				Type: model.NodeTypeEnd,
			},
		},
		Edges: []model.Edge{
			{
				From: "trigger",
				To:   "agent",
			},
			{
				From: "agent",
				To:   "end",
			},
		},
	}
	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}
	return data
}
