package repo

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
