package service

import (
	"context"
	"testing"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/agentdsl/model"
)

func TestIncompleteDraftCanAutosaveButCannotRunOrPublish(t *testing.T) {
	draft := validDefinition()
	draft.Nodes[1].AgentConfig.Provider = ""
	repo := &memoryDraftRepository{definition: draft}
	service := New(repo)
	request := dto.UpdateDraftRequest{Definition: *service.toDTO(draft)}

	if _, err := service.UpdateDraft(context.Background(), draft.ID, request); err != nil {
		t.Fatalf("UpdateDraft should preserve incomplete work, got: %v", err)
	}
	if _, err := service.GetDraft(context.Background(), draft.ID); err != nil {
		t.Fatalf("GetDraft should return incomplete work, got: %v", err)
	}
	if _, err := service.GetRunnableDraft(context.Background(), draft.ID); err == nil {
		t.Fatal("GetRunnableDraft should reject an incomplete provider")
	}
	if _, err := service.Publish(context.Background(), draft.ID); err == nil {
		t.Fatal("Publish should reject an incomplete provider")
	}
	if repo.publishCount != 0 {
		t.Fatalf("publish count = %d, want 0", repo.publishCount)
	}
}

type memoryDraftRepository struct {
	definition   *model.AgentDefinition
	publishCount int
}

func (r *memoryDraftRepository) GetDefinition(context.Context, string) (*model.AgentDefinition, error) {
	return r.definition, nil
}

func (r *memoryDraftRepository) GetDraft(context.Context, string) (*model.AgentDefinition, error) {
	copy := *r.definition
	copy.Nodes = append([]model.Node(nil), r.definition.Nodes...)
	copy.Edges = append([]model.Edge(nil), r.definition.Edges...)
	return &copy, nil
}

func (r *memoryDraftRepository) UpdateDraft(_ context.Context, _ string, definition model.AgentDefinition) error {
	r.definition = &definition
	return nil
}

func (r *memoryDraftRepository) Publish(context.Context, string) (*model.DefinitionRecord, error) {
	r.publishCount += 1
	return &model.DefinitionRecord{AgentID: r.definition.ID, State: model.DefinitionStatePublished}, nil
}

func (r *memoryDraftRepository) ListVersions(context.Context, string) ([]model.DefinitionRecord, error) {
	return nil, nil
}

func (r *memoryDraftRepository) Rollback(context.Context, string, string) error {
	return nil
}

func (r *memoryDraftRepository) ListAgents(context.Context) ([]model.AgentSummary, error) {
	return nil, nil
}
