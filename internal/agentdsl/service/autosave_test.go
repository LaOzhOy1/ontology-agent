package service

import (
	"context"
	"strings"
	"testing"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/agentdsl/model"
)

func TestUpdateDraftPersistsValidatedOntologyAndMappingFiles(t *testing.T) {
	draft := validDefinition()
	draft.OntologyFile = &model.TTLFile{
		FileName: "ontology.ttl",
		Content:  "@prefix owl: <http://www.w3.org/2002/07/owl#> .\n<#Enterprise> a owl:Class .",
	}
	draft.MappingFile = &model.TTLFile{
		FileName: "mapping.ttl",
		Content:  "@prefix rr: <http://www.w3.org/ns/r2rml#> .\n<#EnterpriseMap> a rr:TriplesMap .",
	}
	repo := &memoryDraftRepository{definition: validDefinition()}
	service := New(repo)

	result, err := service.UpdateDraft(context.Background(), draft.ID, dto.UpdateDraftRequest{Definition: *service.toDTO(draft)})
	if err != nil {
		t.Fatalf("UpdateDraft returned error: %v", err)
	}
	if result.OntologyFile == nil || result.MappingFile == nil {
		t.Fatal("TTL files were not returned")
	}
	if result.OntologyFile.MediaType != "text/turtle" || len(result.OntologyFile.SHA256) != 64 {
		t.Fatalf("ontology metadata = %#v, want normalized media type and SHA-256", result.OntologyFile)
	}
	if result.MappingFile.MediaType != "text/turtle" || len(result.MappingFile.SHA256) != 64 {
		t.Fatalf("mapping metadata = %#v, want normalized media type and SHA-256", result.MappingFile)
	}
}

func TestUpdateDraftRejectsIncompleteOrSwappedTTLFiles(t *testing.T) {
	tests := []struct {
		name      string
		ontology  *model.TTLFile
		mapping   *model.TTLFile
		wantError string
	}{
		{
			name:      "missing mapping",
			ontology:  &model.TTLFile{FileName: "ontology.ttl", Content: "@prefix owl: <http://www.w3.org/2002/07/owl#> . <#A> a owl:Class ."},
			wantError: "mapping_file is required",
		},
		{
			name:      "mapping is not r2rml",
			ontology:  &model.TTLFile{FileName: "ontology.ttl", Content: "@prefix owl: <http://www.w3.org/2002/07/owl#> . <#A> a owl:Class ."},
			mapping:   &model.TTLFile{FileName: "mapping.ttl", Content: "@prefix owl: <http://www.w3.org/2002/07/owl#> . <#B> a owl:Class ."},
			wantError: "R2RML",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			draft := validDefinition()
			draft.OntologyFile = tt.ontology
			draft.MappingFile = tt.mapping
			service := New(&memoryDraftRepository{definition: validDefinition()})
			_, err := service.UpdateDraft(context.Background(), draft.ID, dto.UpdateDraftRequest{Definition: *service.toDTO(draft)})
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("error = %v, want containing %q", err, tt.wantError)
			}
		})
	}
}

func TestUpdateDraftRequiresTTLPairForANewAgent(t *testing.T) {
	draft := validDefinition()
	draft.ID = "new-agent"
	service := New(&memoryDraftRepository{})

	_, err := service.UpdateDraft(context.Background(), draft.ID, dto.UpdateDraftRequest{Definition: *service.toDTO(draft)})
	if err == nil || !strings.Contains(err.Error(), "required when creating an agent") {
		t.Fatalf("error = %v, want creation TTL requirement", err)
	}
}

func TestUpdateDraftAcceptsPublishedOntologyReferenceForANewAgent(t *testing.T) {
	draft := validDefinition()
	draft.ID = "registry-agent"
	draft.OntologyRef = &model.OntologyReference{OntologyID: "business"}
	service := New(&memoryDraftRepository{})

	result, err := service.UpdateDraft(context.Background(), draft.ID, dto.UpdateDraftRequest{Definition: *service.toDTO(draft)})
	if err != nil {
		t.Fatalf("UpdateDraft returned error: %v", err)
	}
	if result.OntologyRef == nil || result.OntologyRef.Namespace != "default" || result.OntologyRef.Version != "1" {
		t.Fatalf("ontology_ref = %#v", result.OntologyRef)
	}
}

func TestUpdateDraftAcceptsOntologyBindingForANewAgent(t *testing.T) {
	draft := validDefinition()
	draft.ID = "binding-agent"
	draft.OntologyBinding = &model.OntologyBinding{OntologyID: "business"}
	service := New(&memoryDraftRepository{})

	result, err := service.UpdateDraft(context.Background(), draft.ID, dto.UpdateDraftRequest{Definition: *service.toDTO(draft)})
	if err != nil {
		t.Fatalf("UpdateDraft returned error: %v", err)
	}
	if result.OntologyBinding == nil || result.OntologyBinding.OntologyID != "business" {
		t.Fatalf("ontology_binding = %#v", result.OntologyBinding)
	}
}

func TestUpdateDraftAcceptsFundaryPipelineForANewAgent(t *testing.T) {
	draft := validDefinition()
	draft.ID = "fundary-agent"
	draft.FundaryPipeline = &model.FundaryPipelineBinding{
		PipelineID: " pipeline-a ",
		SchemaID:   " schema-a ",
	}
	service := New(&memoryDraftRepository{})

	result, err := service.UpdateDraft(context.Background(), draft.ID, dto.UpdateDraftRequest{Definition: *service.toDTO(draft)})
	if err != nil {
		t.Fatalf("UpdateDraft returned error: %v", err)
	}
	if result.FundaryPipeline == nil ||
		result.FundaryPipeline.PipelineID != "pipeline-a" ||
		result.FundaryPipeline.SchemaID != "schema-a" {
		t.Fatalf("fundary_pipeline = %#v", result.FundaryPipeline)
	}
}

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
	if r.definition == nil {
		return nil, nil
	}
	copy := *r.definition
	copy.Nodes = append([]model.Node(nil), r.definition.Nodes...)
	copy.Edges = append([]model.Edge(nil), r.definition.Edges...)
	return &copy, nil
}

func (r *memoryDraftRepository) DraftExists(_ context.Context, agentID string) (bool, error) {
	return r.definition != nil && r.definition.ID == agentID, nil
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
