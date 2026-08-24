// Package service validates and exposes Agent DSL definitions.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/agentdsl/model"
	"ontofly/internal/tenancy"
)

// DefinitionRepository loads raw Agent DSL definitions.
type DefinitionRepository interface {
	GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error)
}

// DraftRepository manages draft, published, and archived Agent definitions.
type DraftRepository interface {
	GetDraft(ctx context.Context, agentID string) (*model.AgentDefinition, error)
	DraftExists(ctx context.Context, agentID string) (bool, error)
	UpdateDraft(ctx context.Context, agentID string, definition model.AgentDefinition) error
	Publish(ctx context.Context, agentID string) (*model.DefinitionRecord, error)
	ListVersions(ctx context.Context, agentID string) ([]model.DefinitionRecord, error)
	Rollback(ctx context.Context, agentID string, recordID string) error
	ListAgents(ctx context.Context) ([]model.AgentSummary, error)
}

// ScopedRepository enforces tenant ownership in the persistence layer. MySQL
// implements this interface; local repositories keep the single-user contract.
type ScopedRepository interface {
	GetDefinitionForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string) (*model.AgentDefinition, error)
	GetDraftForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string) (*model.AgentDefinition, error)
	DraftExistsForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string) (bool, error)
	UpdateDraftForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string, definition model.AgentDefinition) error
	PublishForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string) (*model.DefinitionRecord, error)
	ListVersionsForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string) ([]model.DefinitionRecord, error)
	RollbackForScope(ctx context.Context, scope tenancy.AccessScope, agentRef, recordID string) error
	ArchiveForScope(ctx context.Context, scope tenancy.AccessScope, agentRef string) error
	ListAgentsForScope(ctx context.Context, scope tenancy.AccessScope) ([]model.AgentSummary, error)
}

// PinnedDefinitionRepository loads the exact immutable definition selected
// when a conversation Run was accepted.
type PinnedDefinitionRepository interface {
	GetDefinitionRecordForScope(
		ctx context.Context,
		scope tenancy.AccessScope,
		agentUID string,
		recordID uint64,
	) (*model.AgentDefinition, error)
}

// SystemRepository exposes system-owned Agent operations separately from
// tenant Agent operations so platform routes cannot resolve a user resource.
type SystemRepository interface {
	GetSystemDraft(ctx context.Context, agentRef string) (*model.AgentDefinition, error)
	UpdateSystemDraft(ctx context.Context, scope tenancy.AccessScope, agentRef string, definition model.AgentDefinition) error
	PublishSystem(ctx context.Context, scope tenancy.AccessScope, agentRef string) (*model.DefinitionRecord, error)
}

// ModelConfigValidator validates provider/model selections against the loaded
// provider manifests without coupling the DSL package to provider implementations.
type ModelConfigValidator interface {
	ValidateSelection(providerID string, modelID string, temperature float64, parameters map[string]float64) error
}

// OntologyBindingValidator checks that an ontology_id references a published
// ontology in the registry. Implementations live outside this package to avoid
// circular imports with the ontology service.
type OntologyBindingValidator interface {
	ValidateOntologyBinding(ctx context.Context, ontologyID, version string) error
}

// Service provides validated Agent DSL documents to workflow execution.
type Service struct {
	repo              DefinitionRepository
	modelValidator    ModelConfigValidator
	ontologyValidator OntologyBindingValidator
}

// New creates an Agent DSL service.
func New(repo DefinitionRepository, validators ...ModelConfigValidator) *Service {
	service := &Service{repo: repo}
	if len(validators) > 0 {
		service.modelValidator = validators[0]
	}
	return service
}

// WithOntologyValidator attaches an ontology binding validator.
func (s *Service) WithOntologyValidator(v OntologyBindingValidator) *Service {
	s.ontologyValidator = v
	return s
}

// GetDefinition loads and validates an Agent DSL document.
func (s *Service) GetDefinition(ctx context.Context, agentID string) (*dto.AgentDefinition, error) {
	definition, err := s.getDefinition(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if err := s.validate(definition); err != nil {
		return nil, err
	}
	return s.toDTO(definition), nil
}

// GetDefinitionRecord loads and validates one exact published or archived
// definition record. Draft records are never runnable through this path.
func (s *Service) GetDefinitionRecord(
	ctx context.Context,
	agentUID string,
	recordID uint64,
) (*dto.AgentDefinition, error) {
	repo, ok := s.repo.(PinnedDefinitionRepository)
	if !ok {
		return nil, fmt.Errorf("pinned definition loading is not supported")
	}
	scope, err := tenancy.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	definition, err := repo.GetDefinitionRecordForScope(ctx, scope, agentUID, recordID)
	if err != nil {
		return nil, err
	}
	if err := s.validate(definition); err != nil {
		return nil, err
	}
	return s.toDTO(definition), nil
}

// GetDraft returns the editable draft DSL.
func (s *Service) GetDraft(ctx context.Context, agentID string) (*dto.AgentDefinition, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	definition, err := s.getDraft(ctx, repo, agentID)
	if err != nil {
		return nil, err
	}
	return s.toDTO(definition), nil
}

// GetRunnableDraft returns the editable draft only when it satisfies all
// runtime constraints. Editing APIs intentionally allow incomplete drafts so
// autosave never destroys in-progress work.
func (s *Service) GetRunnableDraft(ctx context.Context, agentID string) (*dto.AgentDefinition, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	definition, err := s.getDraft(ctx, repo, agentID)
	if err != nil {
		return nil, err
	}
	if err := s.validate(definition); err != nil {
		return nil, err
	}
	return s.toDTO(definition), nil
}

// UpdateDraft overwrites the draft DSL using last-writer-wins semantics.
func (s *Service) UpdateDraft(ctx context.Context, agentID string, request dto.UpdateDraftRequest) (*dto.AgentDefinition, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	definition := s.toModel(request.Definition)
	definition.ID = agentID
	exists, err := s.draftExists(ctx, repo, agentID)
	if err != nil {
		return nil, err
	}
	if !exists && definition.FundaryPipeline == nil && definition.OntologyBinding == nil && definition.OntologyRef == nil && definition.OntologyFile == nil && definition.MappingFile == nil {
		return nil, fmt.Errorf("fundary_pipeline, ontology_binding, ontology_ref, or ontology_file and mapping_file are required when creating an agent")
	}
	if err := normalizeOntologyReference(definition.OntologyRef); err != nil {
		return nil, err
	}
	if err := normalizeOntologyBinding(definition.OntologyBinding); err != nil {
		return nil, err
	}
	if err := normalizeFundaryPipeline(definition.FundaryPipeline); err != nil {
		return nil, err
	}
	if err := s.validateOntologyExists(ctx, definition.OntologyBinding); err != nil {
		return nil, err
	}
	if err := normalizeAndValidateTTLFiles(&definition); err != nil {
		return nil, err
	}
	if err := s.updateDraft(ctx, repo, agentID, definition); err != nil {
		return nil, err
	}
	return s.GetDraft(ctx, agentID)
}

// CreateAgent creates a new user-owned draft. Existing resources in the
// caller's scope are rejected instead of being overwritten.
func (s *Service) CreateAgent(ctx context.Context, request dto.CreateAgentRequest) (*dto.AgentDefinition, error) {
	agentKey := strings.TrimSpace(request.AgentKey)
	if agentKey == "" {
		return nil, fmt.Errorf("agent_key is required")
	}
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	exists, err := s.draftExists(ctx, repo, agentKey)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, tenancy.ErrConflict
	}
	return s.UpdateDraft(ctx, agentKey, dto.UpdateDraftRequest{Definition: request.Definition})
}

func normalizeOntologyReference(reference *model.OntologyReference) error {
	if reference == nil {
		return nil
	}
	reference.Namespace = strings.TrimSpace(reference.Namespace)
	reference.OntologyID = strings.TrimSpace(reference.OntologyID)
	reference.Version = strings.TrimSpace(reference.Version)
	if reference.Namespace == "" {
		reference.Namespace = "default"
	}
	if reference.Version == "" {
		reference.Version = "1"
	}
	if reference.OntologyID == "" {
		return fmt.Errorf("ontology_ref.ontology_id is required")
	}
	return nil
}

// normalizeOntologyBinding trims an ontology service binding and requires the
// ontology id when a binding is present. Version stays optional: an empty
// version means the ontology service resolves the latest published version.
func normalizeOntologyBinding(binding *model.OntologyBinding) error {
	if binding == nil {
		return nil
	}
	binding.OntologyID = strings.TrimSpace(binding.OntologyID)
	binding.Version = strings.TrimSpace(binding.Version)
	if binding.OntologyID == "" {
		return fmt.Errorf("ontology_binding.ontology_id is required")
	}
	mappingIDs := make([]string, 0, len(binding.MappingIDs))
	for _, id := range binding.MappingIDs {
		if id = strings.TrimSpace(id); id != "" {
			mappingIDs = append(mappingIDs, id)
		}
	}
	binding.MappingIDs = mappingIDs
	return nil
}

func normalizeFundaryPipeline(binding *model.FundaryPipelineBinding) error {
	if binding == nil {
		return nil
	}
	binding.PipelineID = strings.TrimSpace(binding.PipelineID)
	binding.SchemaID = strings.TrimSpace(binding.SchemaID)
	if binding.PipelineID == "" {
		return fmt.Errorf("fundary_pipeline.pipeline_id is required")
	}
	return nil
}

const maxTTLFileBytes = 20 << 20

func normalizeAndValidateTTLFiles(definition *model.AgentDefinition) error {
	if definition.OntologyFile == nil && definition.MappingFile == nil {
		// Definitions created before ontology-backed Agents remain editable.
		return nil
	}
	if definition.OntologyFile == nil {
		return fmt.Errorf("ontology_file is required when mapping_file is provided")
	}
	if definition.MappingFile == nil {
		return fmt.Errorf("mapping_file is required when ontology_file is provided")
	}
	if err := normalizeTTLFile(definition.OntologyFile, "ontology_file"); err != nil {
		return err
	}
	if err := normalizeTTLFile(definition.MappingFile, "mapping_file"); err != nil {
		return err
	}

	ontology := strings.ToLower(definition.OntologyFile.Content)
	if !strings.Contains(ontology, "owl:class") &&
		!strings.Contains(ontology, "owl:ontology") &&
		!strings.Contains(ontology, "owl:objectproperty") &&
		!strings.Contains(ontology, "owl:datatypeproperty") &&
		!strings.Contains(ontology, "rdfs:class") {
		return fmt.Errorf("ontology_file does not contain recognizable ontology declarations")
	}
	mapping := strings.ToLower(definition.MappingFile.Content)
	if !strings.Contains(mapping, "http://www.w3.org/ns/r2rml#") || !strings.Contains(mapping, "triplesmap") {
		return fmt.Errorf("mapping_file must be an R2RML Turtle document containing rr:TriplesMap")
	}
	return nil
}

func normalizeTTLFile(file *model.TTLFile, field string) error {
	file.FileName = strings.TrimSpace(file.FileName)
	if file.FileName == "" {
		return fmt.Errorf("%s.file_name is required", field)
	}
	if strings.ContainsAny(file.FileName, "/\\\x00") || !strings.EqualFold(filepath.Ext(file.FileName), ".ttl") {
		return fmt.Errorf("%s.file_name must be a plain .ttl file name", field)
	}
	if file.Content == "" {
		return fmt.Errorf("%s.content is required", field)
	}
	if len(file.Content) > maxTTLFileBytes {
		return fmt.Errorf("%s exceeds the 20 MiB size limit", field)
	}
	if !utf8.ValidString(file.Content) {
		return fmt.Errorf("%s.content must be valid UTF-8", field)
	}
	lower := strings.ToLower(file.Content)
	if !strings.Contains(lower, "@prefix") && !strings.Contains(lower, "prefix ") {
		return fmt.Errorf("%s.content is not recognizable Turtle", field)
	}
	file.MediaType = "text/turtle"
	file.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(file.Content)))
	return nil
}

// Publish archives the previous published DSL and promotes the current draft.
func (s *Service) Publish(ctx context.Context, agentID string) (*dto.Version, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	draft, err := s.getDraft(ctx, repo, agentID)
	if err != nil {
		return nil, err
	}
	if err := s.validate(draft); err != nil {
		return nil, fmt.Errorf("draft is not publishable: %w", err)
	}
	// Require ontology_binding for non-builder agents at publish time.
	if draft.FundaryPipeline == nil && draft.OntologyBinding == nil && draft.OntologyFile == nil && !strings.HasPrefix(agentID, "agent-builder") {
		return nil, fmt.Errorf("draft is not publishable: fundary_pipeline or ontology_binding is required")
	}
	if err := s.validateOntologyExists(ctx, draft.OntologyBinding); err != nil {
		return nil, fmt.Errorf("draft is not publishable: %w", err)
	}
	record, err := s.publish(ctx, repo, agentID)
	if err != nil {
		return nil, err
	}
	version := toVersion(*record)
	return &version, nil
}

// ListVersions returns draft, published, and archived records for one Agent.
func (s *Service) ListVersions(ctx context.Context, agentID string) ([]dto.Version, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	records, err := s.listVersions(ctx, repo, agentID)
	if err != nil {
		return nil, err
	}
	versions := make([]dto.Version, 0, len(records))
	for _, record := range records {
		versions = append(versions, toVersion(record))
	}
	return versions, nil
}

// Rollback copies an archived record into draft.
func (s *Service) Rollback(ctx context.Context, agentID string, request dto.RollbackRequest) (*dto.AgentDefinition, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	if request.RecordID == "" {
		return nil, fmt.Errorf("record_id is required")
	}
	if err := s.rollback(ctx, repo, agentID, request.RecordID); err != nil {
		return nil, err
	}
	return s.GetDraft(ctx, agentID)
}

// ArchiveAgent hides an Agent from runtime and future edits without deleting
// its definitions.
func (s *Service) ArchiveAgent(ctx context.Context, agentRef string) error {
	repo, err := s.draftRepo()
	if err != nil {
		return err
	}
	scoped, ok := repo.(ScopedRepository)
	if !ok {
		return fmt.Errorf("Agent archive requires the tenant repository")
	}
	scope, err := tenancy.RequireUser(ctx)
	if err != nil {
		return err
	}
	return scoped.ArchiveForScope(ctx, scope, agentRef)
}

// GetSystemAgent returns one system-owned draft to a platform administrator.
func (s *Service) GetSystemAgent(ctx context.Context, agentRef string) (*dto.AgentDefinition, error) {
	if _, err := tenancy.RequirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	repo, err := s.systemRepo()
	if err != nil {
		return nil, err
	}
	definition, err := repo.GetSystemDraft(ctx, agentRef)
	if err != nil {
		return nil, err
	}
	return s.toDTO(definition), nil
}

// UpdateSystemAgentDraft updates only a system-owned Agent.
func (s *Service) UpdateSystemAgentDraft(
	ctx context.Context,
	agentRef string,
	request dto.UpdateDraftRequest,
) (*dto.AgentDefinition, error) {
	scope, err := tenancy.RequirePlatformAdmin(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.systemRepo()
	if err != nil {
		return nil, err
	}
	definition := s.toModel(request.Definition)
	if err := normalizeOntologyReference(definition.OntologyRef); err != nil {
		return nil, err
	}
	if err := normalizeOntologyBinding(definition.OntologyBinding); err != nil {
		return nil, err
	}
	if err := normalizeFundaryPipeline(definition.FundaryPipeline); err != nil {
		return nil, err
	}
	if err := s.validateOntologyExists(ctx, definition.OntologyBinding); err != nil {
		return nil, err
	}
	if err := normalizeAndValidateTTLFiles(&definition); err != nil {
		return nil, err
	}
	if err := repo.UpdateSystemDraft(ctx, scope, agentRef, definition); err != nil {
		return nil, err
	}
	return s.GetSystemAgent(ctx, agentRef)
}

// PublishSystemAgent publishes only a system-owned Agent.
func (s *Service) PublishSystemAgent(ctx context.Context, agentRef string) (*dto.Version, error) {
	scope, err := tenancy.RequirePlatformAdmin(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := s.systemRepo()
	if err != nil {
		return nil, err
	}
	draft, err := repo.GetSystemDraft(ctx, agentRef)
	if err != nil {
		return nil, err
	}
	if err := s.validate(draft); err != nil {
		return nil, fmt.Errorf("draft is not publishable: %w", err)
	}
	if draft.FundaryPipeline == nil && draft.OntologyBinding == nil && draft.OntologyFile == nil &&
		!strings.HasPrefix(draft.ID, "agent-builder") {
		return nil, fmt.Errorf("draft is not publishable: fundary_pipeline or ontology_binding is required")
	}
	if err := s.validateOntologyExists(ctx, draft.OntologyBinding); err != nil {
		return nil, fmt.Errorf("draft is not publishable: %w", err)
	}
	record, err := repo.PublishSystem(ctx, scope, agentRef)
	if err != nil {
		return nil, err
	}
	version := toVersion(*record)
	return &version, nil
}

// ListAgents returns per-agent summaries for the space listing.
func (s *Service) ListAgents(ctx context.Context) ([]dto.AgentSummary, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	summaries, err := s.listAgents(ctx, repo)
	if err != nil {
		return nil, err
	}
	result := make([]dto.AgentSummary, 0, len(summaries))
	for _, summary := range summaries {
		result = append(result, dto.AgentSummary{
			AgentUID:       summary.AgentUID,
			AgentID:        summary.AgentID,
			State:          summary.State,
			NodeCount:      summary.NodeCount,
			AgentNodeCount: summary.AgentNodeCount,
			HasDraft:       summary.HasDraft,
			HasPublished:   summary.HasPublished,
			PublishedAt:    summary.PublishedAt,
		})
	}
	return result, nil
}

func (s *Service) getDefinition(ctx context.Context, agentRef string) (*model.AgentDefinition, error) {
	if repo, ok := s.repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return nil, err
		}
		return repo.GetDefinitionForScope(ctx, scope, agentRef)
	}
	return s.repo.GetDefinition(ctx, agentRef)
}

func (s *Service) getDraft(ctx context.Context, repo DraftRepository, agentRef string) (*model.AgentDefinition, error) {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return nil, err
		}
		return scoped.GetDraftForScope(ctx, scope, agentRef)
	}
	return repo.GetDraft(ctx, agentRef)
}

func (s *Service) draftExists(ctx context.Context, repo DraftRepository, agentRef string) (bool, error) {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return false, err
		}
		return scoped.DraftExistsForScope(ctx, scope, agentRef)
	}
	return repo.DraftExists(ctx, agentRef)
}

func (s *Service) updateDraft(ctx context.Context, repo DraftRepository, agentRef string, definition model.AgentDefinition) error {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return err
		}
		return scoped.UpdateDraftForScope(ctx, scope, agentRef, definition)
	}
	return repo.UpdateDraft(ctx, agentRef, definition)
}

func (s *Service) publish(ctx context.Context, repo DraftRepository, agentRef string) (*model.DefinitionRecord, error) {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return nil, err
		}
		return scoped.PublishForScope(ctx, scope, agentRef)
	}
	return repo.Publish(ctx, agentRef)
}

func (s *Service) listVersions(ctx context.Context, repo DraftRepository, agentRef string) ([]model.DefinitionRecord, error) {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return nil, err
		}
		return scoped.ListVersionsForScope(ctx, scope, agentRef)
	}
	return repo.ListVersions(ctx, agentRef)
}

func (s *Service) rollback(ctx context.Context, repo DraftRepository, agentRef, recordID string) error {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return err
		}
		return scoped.RollbackForScope(ctx, scope, agentRef, recordID)
	}
	return repo.Rollback(ctx, agentRef, recordID)
}

func (s *Service) listAgents(ctx context.Context, repo DraftRepository) ([]model.AgentSummary, error) {
	if scoped, ok := repo.(ScopedRepository); ok {
		scope, err := tenancy.RequireUser(ctx)
		if err != nil {
			return nil, err
		}
		return scoped.ListAgentsForScope(ctx, scope)
	}
	return repo.ListAgents(ctx)
}

func (s *Service) draftRepo() (DraftRepository, error) {
	repo, ok := s.repo.(DraftRepository)
	if !ok {
		return nil, fmt.Errorf("draft repository is not configured")
	}
	return repo, nil
}

func (s *Service) systemRepo() (SystemRepository, error) {
	repo, ok := s.repo.(SystemRepository)
	if !ok {
		return nil, fmt.Errorf("system Agent repository is not configured")
	}
	return repo, nil
}

// validateOntologyExists checks the ontology_binding references a published ontology.
func (s *Service) validateOntologyExists(ctx context.Context, binding *model.OntologyBinding) error {
	if binding == nil || s.ontologyValidator == nil {
		return nil
	}
	return s.ontologyValidator.ValidateOntologyBinding(ctx, binding.OntologyID, binding.Version)
}

func (s *Service) validate(definition *model.AgentDefinition) error {
	if definition == nil {
		return fmt.Errorf("agent definition is empty")
	}
	if err := normalizeAndValidateTTLFiles(definition); err != nil {
		return err
	}
	if definition.ID == "" {
		return fmt.Errorf("agent definition id is required")
	}
	if definition.SemanticBundleRef != nil {
		if strings.TrimSpace(definition.SemanticBundleRef.BundleID) == "" || strings.TrimSpace(definition.SemanticBundleRef.Version) == "" {
			return fmt.Errorf("semantic_bundle_ref requires bundle_id and version")
		}
	}
	if err := normalizeOntologyBinding(definition.OntologyBinding); err != nil {
		return err
	}
	if err := normalizeFundaryPipeline(definition.FundaryPipeline); err != nil {
		return err
	}
	if definition.Execution.FailureStrategy == "" {
		definition.Execution.FailureStrategy = model.FailureStrategyFailFast
	}
	if definition.Execution.FailureStrategy != model.FailureStrategyFailFast &&
		definition.Execution.FailureStrategy != model.FailureStrategyBestEffort {
		return fmt.Errorf("unsupported failure_strategy %q", definition.Execution.FailureStrategy)
	}

	declaredChatVars, err := validateChatVariableDecls(definition.ChatVariables)
	if err != nil {
		return err
	}
	if err := validateEnvVariableDecls(definition.EnvironmentVariables); err != nil {
		return err
	}

	if err := s.validateGraph(definition.Nodes, definition.Edges, false, declaredChatVars); err != nil {
		return err
	}

	if err := s.validateHITLPlacement(definition); err != nil {
		return err
	}
	return nil
}

// validateTriggerConfig checks declared entry input variables. Names must match
// ^[a-zA-Z0-9_]+$ and not start with a digit, mirroring portai's start node.
func validateTriggerConfig(config *model.TriggerConfig) error {
	if config == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, variable := range config.Variables {
		name := strings.TrimSpace(variable.Name)
		if !isValidVariableName(name) {
			return fmt.Errorf("invalid trigger input variable name %q", variable.Name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate trigger input variable %q", name)
		}
		seen[name] = true
	}
	return nil
}

// isValidVariableName enforces ^[a-zA-Z0-9_]+$ without a leading digit.
func isValidVariableName(name string) bool {
	if name == "" {
		return false
	}
	for index, r := range name {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if !isLetter && !isDigit && r != '_' {
			return false
		}
		if index == 0 && isDigit {
			return false
		}
	}
	return true
}

// validateEnvVariableDecls checks top-level environment variable declarations.
func validateEnvVariableDecls(decls []model.EnvVariableDecl) error {
	seen := map[string]bool{}
	for _, decl := range decls {
		name := strings.TrimSpace(decl.Name)
		if name == "" {
			return fmt.Errorf("environment variable name is required")
		}
		if seen[name] {
			return fmt.Errorf("duplicate environment variable %q", name)
		}
		seen[name] = true
	}
	return nil
}

// validateChatVariableDecls checks top-level conversation variable declarations
// and returns the set of declared names for reference validation.
func validateChatVariableDecls(decls []model.ChatVariableDecl) (map[string]bool, error) {
	declared := map[string]bool{}
	for _, decl := range decls {
		name := strings.TrimSpace(decl.Name)
		if name == "" {
			return nil, fmt.Errorf("chat variable name is required")
		}
		if declared[name] {
			return nil, fmt.Errorf("duplicate chat variable %q", name)
		}
		declared[name] = true
	}
	return declared, nil
}

func (s *Service) validateGraph(nodes []model.Node, edges []model.Edge, nested bool, declaredChatVars map[string]bool) error {
	if len(nodes) < 2 {
		return fmt.Errorf("workflow requires at least a trigger and an end node")
	}
	if len(edges) == 0 {
		return fmt.Errorf("workflow requires at least one edge")
	}

	nodeByID := make(map[string]model.Node, len(nodes))
	typeCount := map[model.NodeType]int{}
	for index := range nodes {
		node := &nodes[index]
		if node.ID == "" {
			return fmt.Errorf("node id is required")
		}
		if _, exists := nodeByID[node.ID]; exists {
			return fmt.Errorf("duplicate node id %q", node.ID)
		}
		if node.AgentConfig == nil && node.LegacyConfig != nil && node.Type == model.NodeTypeAgent {
			node.AgentConfig = node.LegacyConfig
			node.LegacyConfig = nil
		}

		var err error
		switch node.Type {
		case model.NodeTypeTrigger:
			err = validateTriggerConfig(node.TriggerConfig)
		case model.NodeTypeEnd:
			err = validateEndConfig(node.EndConfig)
		case model.NodeTypeAggregator:
			err = validateAggregatorConfig(node.AggregatorConfig)
		case model.NodeTypeAssigner:
			err = validateAssignerConfig(node.AssignerConfig, declaredChatVars)
		case model.NodeTypeParamExtr:
			err = s.validateParameterExtractConfig(node.ParamExtrConfig)
		case model.NodeTypeAgent:
			if node.AgentConfig == nil {
				err = fmt.Errorf("agent_config is required")
			} else if nested && node.AgentConfig.HITL {
				err = fmt.Errorf("hitl is not supported inside a for body")
			} else {
				err = s.validateAgentConfig(*node.AgentConfig)
			}
		case model.NodeTypeTool:
			err = validateToolConfig(node.ToolConfig)
		case model.NodeTypeCode:
			err = validateCodeConfig(node.CodeConfig)
		case model.NodeTypeIfElse:
			err = validateIfElseConfig(node.IfElseConfig)
		default:
			return fmt.Errorf("unsupported node type %q", node.Type)
		}
		if err != nil {
			return fmt.Errorf("node %q config invalid: %w", node.ID, err)
		}
		nodeByID[node.ID] = *node
		typeCount[node.Type]++
	}
	if typeCount[model.NodeTypeTrigger] != 1 || typeCount[model.NodeTypeEnd] != 1 {
		return fmt.Errorf("workflow requires exactly one trigger and one end node")
	}
	if err := validateIfElseStructuredOutputSelectors(nodes, nodeByID); err != nil {
		return err
	}

	seenEdges := map[string]bool{}
	branchHandles := map[string]map[string]bool{}
	for _, edge := range edges {
		from, ok := nodeByID[edge.From]
		if !ok {
			return fmt.Errorf("edge from node %q not found", edge.From)
		}
		to, ok := nodeByID[edge.To]
		if !ok {
			return fmt.Errorf("edge to node %q not found", edge.To)
		}
		if from.Type == model.NodeTypeEnd {
			return fmt.Errorf("end node cannot have outgoing edges")
		}
		if to.Type == model.NodeTypeTrigger {
			return fmt.Errorf("trigger node cannot have incoming edges")
		}
		if from.Type == model.NodeTypeIfElse && strings.TrimSpace(edge.SourceHandle) == "" {
			return fmt.Errorf("if_else edge %q -> %q requires source_handle", edge.From, edge.To)
		}
		if from.Type != model.NodeTypeIfElse && edge.SourceHandle != "" {
			return fmt.Errorf("source_handle is only valid on if_else edges")
		}
		key := edge.From + "\x00" + edge.To + "\x00" + edge.SourceHandle
		if seenEdges[key] {
			return fmt.Errorf("duplicate edge %q -> %q", edge.From, edge.To)
		}
		seenEdges[key] = true
		if edge.SourceHandle != "" {
			if branchHandles[edge.From] == nil {
				branchHandles[edge.From] = map[string]bool{}
			}
			branchHandles[edge.From][edge.SourceHandle] = true
		}
	}
	for _, node := range nodes {
		if node.Type != model.NodeTypeIfElse || node.IfElseConfig == nil {
			continue
		}
		for _, conditionCase := range node.IfElseConfig.Cases {
			if !branchHandles[node.ID][conditionCase.ID] {
				return fmt.Errorf("node %q case %q has no matching outgoing edge", node.ID, conditionCase.ID)
			}
		}
		elseID := node.IfElseConfig.ElseCaseID
		if elseID == "" {
			elseID = "else"
		}
		if !branchHandles[node.ID][elseID] {
			return fmt.Errorf("node %q else branch %q has no matching outgoing edge", node.ID, elseID)
		}
	}
	nonLoopEdges := nonLoopBackEdges(nodes, edges)
	if err := validateLoopBackEdges(nodes, edges, nonLoopEdges); err != nil {
		return err
	}
	if err := validateAcyclic(nodes, nonLoopEdges); err != nil {
		return err
	}
	if err := validateConnected(nodes, edges); err != nil {
		return err
	}
	return nil
}

func validateToolConfig(config *model.ToolConfig) error {
	if config == nil {
		return fmt.Errorf("tool_config is required")
	}
	if strings.TrimSpace(config.SkillID) == "" {
		return fmt.Errorf("skill_id is required")
	}
	if strings.TrimSpace(config.ToolName) == "" {
		return fmt.Errorf("tool_name is required")
	}
	if config.TimeoutMS < 0 {
		return fmt.Errorf("timeout_ms must not be negative")
	}
	seen := map[string]bool{}
	for _, input := range config.Inputs {
		name := strings.TrimSpace(input.Name)
		if name == "" {
			return fmt.Errorf("tool input name is required")
		}
		if seen[name] {
			return fmt.Errorf("duplicate tool input %q", name)
		}
		seen[name] = true
		if strings.EqualFold(input.Source, "constant") {
			continue
		}
		if len(input.Selector) == 0 {
			return fmt.Errorf("tool input %q selector is required", name)
		}
	}
	return nil
}

func validateEndConfig(config *model.EndConfig) error {
	if config == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, output := range config.Outputs {
		name := strings.TrimSpace(output.Name)
		if name == "" || len(output.Selector) < 2 {
			return fmt.Errorf("end output name and a two-part selector are required")
		}
		if seen[name] {
			return fmt.Errorf("duplicate end output %q", name)
		}
		seen[name] = true
	}
	return nil
}

func validateAggregatorConfig(config *model.AggregatorConfig) error {
	if config == nil || len(config.Variables) == 0 {
		return fmt.Errorf("aggregator_config requires at least one variable")
	}
	for _, selector := range config.Variables {
		if len(selector) < 2 {
			return fmt.Errorf("aggregator variable selector must have at least two parts")
		}
	}
	return nil
}

func (s *Service) validateParameterExtractConfig(config *model.ParameterExtractConfig) error {
	if config == nil {
		return fmt.Errorf("parameter_extractor_config is required")
	}
	if config.Provider == "" || config.ModelID == "" {
		return fmt.Errorf("parameter extractor requires provider and model_id")
	}
	if strings.TrimSpace(config.Instruction) == "" {
		return fmt.Errorf("parameter extractor instruction is required")
	}
	if len(config.Parameters) == 0 {
		return fmt.Errorf("parameter extractor requires at least one parameter")
	}
	seen := map[string]bool{}
	for _, param := range config.Parameters {
		name := strings.TrimSpace(param.Name)
		if !isValidVariableName(name) {
			return fmt.Errorf("invalid extractor parameter name %q", param.Name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate extractor parameter %q", name)
		}
		seen[name] = true
		switch param.Type {
		case "string", "number", "boolean", "array", "object":
		default:
			return fmt.Errorf("extractor parameter %q has unsupported type %q", name, param.Type)
		}
	}
	if config.Temperature < 0 {
		return fmt.Errorf("temperature must not be negative")
	}
	if s.modelValidator != nil {
		if err := s.modelValidator.ValidateSelection(config.Provider, config.ModelID, config.Temperature, nil); err != nil {
			return err
		}
	}
	return nil
}

func validateAssignerConfig(config *model.AssignerConfig, declaredChatVars map[string]bool) error {
	if config == nil || len(config.Assignments) == 0 {
		return fmt.Errorf("assigner_config requires at least one assignment")
	}
	for _, assignment := range config.Assignments {
		name := strings.TrimSpace(assignment.Variable)
		if name == "" {
			return fmt.Errorf("assignment variable is required")
		}
		if !declaredChatVars[name] {
			return fmt.Errorf("assignment target %q is not a declared chat variable", name)
		}
		if len(assignment.Selector) < 2 {
			return fmt.Errorf("assignment selector must have at least two parts")
		}
	}
	return nil
}

func validateCodeConfig(config *model.CodeConfig) error {
	if config == nil {
		return fmt.Errorf("code_config is required")
	}
	if config.Language == "" {
		config.Language = "javascript"
	}
	if config.Language != "javascript" && config.Language != "nodejs" {
		return fmt.Errorf("unsupported language %q", config.Language)
	}
	if strings.TrimSpace(config.Code) == "" {
		return fmt.Errorf("code is required")
	}
	if config.TimeoutMS == 0 {
		config.TimeoutMS = 5000
	}
	if config.TimeoutMS < 1 || config.TimeoutMS > 30000 {
		return fmt.Errorf("timeout_ms must be between 1 and 30000")
	}
	seen := map[string]bool{}
	for _, binding := range config.Inputs {
		if strings.TrimSpace(binding.Name) == "" || len(binding.Selector) == 0 {
			return fmt.Errorf("code input name and selector are required")
		}
		if seen[binding.Name] {
			return fmt.Errorf("duplicate code input %q", binding.Name)
		}
		seen[binding.Name] = true
	}
	for name, schema := range config.Outputs {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("output name is required")
		}
		if err := validateValueSchema(schema, 0); err != nil {
			return fmt.Errorf("output %q: %w", name, err)
		}
	}
	return nil
}

func validateValueSchema(schema model.ValueSchema, depth int) error {
	if depth > 32 {
		return fmt.Errorf("schema depth exceeds 32")
	}
	allowed := map[string]bool{"any": true, "null": true, "boolean": true, "number": true, "string": true, "list": true, "map": true}
	if !allowed[schema.Type] {
		return fmt.Errorf("unsupported value type %q", schema.Type)
	}
	if schema.Type == "list" && schema.Items != nil {
		if err := validateValueSchema(*schema.Items, depth+1); err != nil {
			return err
		}
	}
	for _, child := range schema.Properties {
		if err := validateValueSchema(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func validateIfElseConfig(config *model.IfElseConfig) error {
	if config == nil || len(config.Cases) == 0 {
		return fmt.Errorf("at least one case is required")
	}
	if config.ElseCaseID == "" {
		config.ElseCaseID = "else"
	}
	seen := map[string]bool{config.ElseCaseID: true}
	for _, conditionCase := range config.Cases {
		if strings.TrimSpace(conditionCase.ID) == "" || seen[conditionCase.ID] {
			return fmt.Errorf("case id is required and must be unique")
		}
		seen[conditionCase.ID] = true
		logical := conditionCase.LogicalOperator
		if logical == "" {
			logical = "and"
		}
		if logical != "and" && logical != "or" {
			return fmt.Errorf("case %q logical_operator must be and or or", conditionCase.ID)
		}
		if len(conditionCase.Conditions) == 0 {
			return fmt.Errorf("case %q requires at least one condition", conditionCase.ID)
		}
		for _, condition := range conditionCase.Conditions {
			if len(condition.Selector) == 0 || strings.TrimSpace(condition.Operator) == "" {
				return fmt.Errorf("case %q condition selector and operator are required", conditionCase.ID)
			}
		}
	}
	if config.Loop.Enabled {
		if !seen[config.Loop.ContinueCaseID] {
			return fmt.Errorf("loop continue_case_id must name an If/Else branch")
		}
		if config.Loop.MaxIterations == 0 {
			config.Loop.MaxIterations = 10
		}
		if config.Loop.MaxIterations < 1 || config.Loop.MaxIterations > 100 {
			return fmt.Errorf("loop max_iterations must be between 1 and 100")
		}
	}
	return nil
}

func validateIfElseStructuredOutputSelectors(nodes []model.Node, nodeByID map[string]model.Node) error {
	for _, node := range nodes {
		if node.Type != model.NodeTypeIfElse || node.IfElseConfig == nil {
			continue
		}
		for _, conditionCase := range node.IfElseConfig.Cases {
			for _, condition := range conditionCase.Conditions {
				if err := validateStructuredOutputSelector(condition.Selector, nodeByID); err != nil {
					return fmt.Errorf("node %q case %q condition selector invalid: %w", node.ID, conditionCase.ID, err)
				}
				if len(condition.ValueSelector) > 0 {
					if err := validateStructuredOutputSelector(condition.ValueSelector, nodeByID); err != nil {
						return fmt.Errorf("node %q case %q value selector invalid: %w", node.ID, conditionCase.ID, err)
					}
				}
			}
		}
	}
	return nil
}

func validateStructuredOutputSelector(selector model.Selector, nodeByID map[string]model.Node) error {
	if len(selector) < 2 || selector[0] == "sys" || selector[0] == "chat" || selector[0] == "env" {
		return nil
	}
	source, ok := nodeByID[selector[0]]
	if !ok || source.Type != model.NodeTypeAgent || selector[1] != "structured_output" {
		return nil
	}
	if source.AgentConfig == nil || !source.AgentConfig.StructuredOutput.Enabled {
		return fmt.Errorf("selector %v references structured_output but agent %q has not enabled structured_output", []string(selector), selector[0])
	}
	if len(selector) == 2 {
		return nil
	}
	if !valueSchemaHasPath(source.AgentConfig.StructuredOutput.Schema, selector[2:]) {
		return fmt.Errorf("selector %v is not declared in agent %q structured_output schema", []string(selector), selector[0])
	}
	return nil
}

func valueSchemaHasPath(schema model.ValueSchema, path []string) bool {
	if len(path) == 0 {
		return true
	}
	switch schema.Type {
	case "map":
		child, ok := schema.Properties[path[0]]
		return ok && valueSchemaHasPath(child, path[1:])
	case "list":
		if schema.Items == nil || path[0] != "0" {
			return false
		}
		return valueSchemaHasPath(*schema.Items, path[1:])
	default:
		return false
	}
}

func nonLoopBackEdges(nodes []model.Node, edges []model.Edge) []model.Edge {
	byID := make(map[string]model.Node, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	result := make([]model.Edge, 0, len(edges))
	for _, edge := range edges {
		node := byID[edge.From]
		if node.Type == model.NodeTypeIfElse && node.IfElseConfig != nil && node.IfElseConfig.Loop.Enabled && edge.SourceHandle == node.IfElseConfig.Loop.ContinueCaseID {
			continue
		}
		result = append(result, edge)
	}
	return result
}

func validateLoopBackEdges(nodes []model.Node, edges, nonLoopEdges []model.Edge) error {
	byID := make(map[string]model.Node, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	for _, edge := range edges {
		node := byID[edge.From]
		if node.Type != model.NodeTypeIfElse || node.IfElseConfig == nil || !node.IfElseConfig.Loop.Enabled || edge.SourceHandle != node.IfElseConfig.Loop.ContinueCaseID {
			continue
		}
		if !hasPath(edge.To, edge.From, nonLoopEdges) {
			return fmt.Errorf("loop branch %q on node %q must connect back to an upstream node", edge.SourceHandle, edge.From)
		}
	}
	return nil
}

func hasPath(start, target string, edges []model.Edge) bool {
	successors := map[string][]string{}
	for _, edge := range edges {
		successors[edge.From] = append(successors[edge.From], edge.To)
	}
	seen := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current == target {
			return true
		}
		for _, next := range successors[current] {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

func (s *Service) validateForConfig(config *model.ForConfig) error {
	if config == nil {
		return fmt.Errorf("for_config is required")
	}
	if len(config.IteratorSelector) == 0 || len(config.OutputSelector) == 0 {
		return fmt.Errorf("iterator_selector and output_selector are required")
	}
	if config.ItemVariable == "" {
		config.ItemVariable = "item"
	}
	if config.IndexVariable == "" {
		config.IndexVariable = "index"
	}
	if config.Parallelism == 0 {
		config.Parallelism = 1
	}
	if config.Parallelism < 1 || config.Parallelism > 32 {
		return fmt.Errorf("parallelism must be between 1 and 32")
	}
	if config.ErrorMode == "" {
		config.ErrorMode = "terminated"
	}
	if config.ErrorMode != "terminated" && config.ErrorMode != "continue-on-error" && config.ErrorMode != "remove-abnormal-output" {
		return fmt.Errorf("unsupported error_mode %q", config.ErrorMode)
	}
	if config.MaxIterations == 0 {
		config.MaxIterations = 1000
	}
	if config.MaxIterations < 1 || config.MaxIterations > 10000 {
		return fmt.Errorf("max_iterations must be between 1 and 10000")
	}
	return s.validateGraph(config.Body.Nodes, config.Body.Edges, true, map[string]bool{})
}

func validateAcyclic(nodes []model.Node, edges []model.Edge) error {
	indegree := make(map[string]int, len(nodes))
	successors := make(map[string][]string, len(nodes))
	for _, node := range nodes {
		indegree[node.ID] = 0
	}
	for _, edge := range edges {
		indegree[edge.To]++
		successors[edge.From] = append(successors[edge.From], edge.To)
	}
	queue := make([]string, 0, len(nodes))
	for id, count := range indegree {
		if count == 0 {
			queue = append(queue, id)
		}
	}
	visited := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		visited++
		for _, next := range successors[id] {
			indegree[next]--
			if indegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	if visited != len(nodes) {
		return fmt.Errorf("workflow contains a cycle")
	}
	return nil
}

func validateConnected(nodes []model.Node, edges []model.Edge) error {
	var triggerID, endID string
	successors := make(map[string][]string, len(nodes))
	predecessors := make(map[string][]string, len(nodes))
	for _, node := range nodes {
		if node.Type == model.NodeTypeTrigger {
			triggerID = node.ID
		}
		if node.Type == model.NodeTypeEnd {
			endID = node.ID
		}
	}
	for _, edge := range edges {
		successors[edge.From] = append(successors[edge.From], edge.To)
		predecessors[edge.To] = append(predecessors[edge.To], edge.From)
	}
	reachableFromStart := traverse(triggerID, successors)
	canReachEnd := traverse(endID, predecessors)
	for _, node := range nodes {
		if !reachableFromStart[node.ID] {
			return fmt.Errorf("node %q is not reachable from trigger", node.ID)
		}
		if !canReachEnd[node.ID] {
			return fmt.Errorf("node %q cannot reach end", node.ID)
		}
	}
	return nil
}

func traverse(start string, adjacency map[string][]string) map[string]bool {
	visited := map[string]bool{}
	if start == "" {
		return visited
	}
	queue := []string{start}
	visited[start] = true
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, next := range adjacency[id] {
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	return visited
}

// validateHITLPlacement rejects HITL on any node that can run concurrently with
// another node. Two nodes are concurrent when neither is reachable from the
// other in the DAG, unless they only live on mutually exclusive If/Else
// branches. A HITL suspend point inside a true parallel branch is disallowed by
// design, so this is caught at validation time rather than at runtime.
func (s *Service) validateHITLPlacement(definition *model.AgentDefinition) error {
	hasHITL := false
	for _, node := range definition.Nodes {
		if node.Type == model.NodeTypeAgent && node.AgentConfig != nil && node.AgentConfig.HITL {
			hasHITL = true
			break
		}
	}
	if !hasHITL {
		return nil
	}

	reachable := reachabilityClosure(definition)
	branchContexts := branchContextsByNode(definition)
	for _, node := range definition.Nodes {
		if node.Type != model.NodeTypeAgent || node.AgentConfig == nil || !node.AgentConfig.HITL {
			continue
		}
		for _, other := range definition.Nodes {
			if other.ID == node.ID {
				continue
			}
			// A HITL agent may sit on one side of an exclusive conditional
			// alongside code/branch/join nodes.  What is unsafe is another
			// independently runnable agent that could suspend concurrently.
			if other.Type != model.NodeTypeAgent {
				continue
			}
			// Reject only when the two agents can share at least one branch
			// execution context.  Different handles of the same If/Else node
			// have no compatible context and are therefore mutually exclusive.
			if !reachable[node.ID][other.ID] && !reachable[other.ID][node.ID] && branchContextsCompatible(branchContexts[node.ID], branchContexts[other.ID]) {
				return fmt.Errorf(
					"node %q has hitl enabled but can run concurrently with %q; hitl is not allowed inside parallel branches",
					node.ID, other.ID,
				)
			}
		}
	}
	return nil
}

// reachabilityClosure returns reachable[a][b] == true when b is reachable from a
// (a == b is treated as reachable).
func reachabilityClosure(definition *model.AgentDefinition) map[string]map[string]bool {
	successors := make(map[string][]string, len(definition.Nodes))
	for _, edge := range definition.Edges {
		successors[edge.From] = append(successors[edge.From], edge.To)
	}
	reachable := make(map[string]map[string]bool, len(definition.Nodes))
	for _, node := range definition.Nodes {
		visited := map[string]bool{node.ID: true}
		stack := []string{node.ID}
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, next := range successors[current] {
				if !visited[next] {
					visited[next] = true
					stack = append(stack, next)
				}
			}
		}
		reachable[node.ID] = visited
	}
	return reachable
}

type branchContext map[string]string

func branchContextsByNode(definition *model.AgentDefinition) map[string]map[string]struct{} {
	nodeByID := make(map[string]model.Node, len(definition.Nodes))
	for _, node := range definition.Nodes {
		nodeByID[node.ID] = node
	}
	successors := make(map[string][]model.Edge, len(definition.Nodes))
	for _, edge := range definition.Edges {
		successors[edge.From] = append(successors[edge.From], edge)
	}
	triggerID := ""
	for _, node := range definition.Nodes {
		if node.Type == model.NodeTypeTrigger {
			triggerID = node.ID
			break
		}
	}
	contexts := make(map[string]map[string]struct{}, len(definition.Nodes))
	if triggerID == "" {
		return contexts
	}
	type state struct {
		nodeID  string
		context branchContext
	}
	queue := []state{{nodeID: triggerID, context: branchContext{}}}
	seen := map[string]map[string]bool{}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		sig := serializeBranchContext(current.context)
		if seen[current.nodeID] == nil {
			seen[current.nodeID] = map[string]bool{}
		}
		if seen[current.nodeID][sig] {
			continue
		}
		seen[current.nodeID][sig] = true
		if contexts[current.nodeID] == nil {
			contexts[current.nodeID] = map[string]struct{}{}
		}
		contexts[current.nodeID][sig] = struct{}{}

		node := nodeByID[current.nodeID]
		for _, edge := range successors[current.nodeID] {
			nextContext := cloneBranchContext(current.context)
			if node.Type == model.NodeTypeIfElse && strings.TrimSpace(edge.SourceHandle) != "" {
				nextContext[node.ID] = edge.SourceHandle
			}
			queue = append(queue, state{nodeID: edge.To, context: nextContext})
		}
	}
	return contexts
}

func branchContextsCompatible(a, b map[string]struct{}) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	for signatureA := range a {
		contextA := parseBranchContext(signatureA)
		for signatureB := range b {
			contextB := parseBranchContext(signatureB)
			if branchContextCompatible(contextA, contextB) {
				return true
			}
		}
	}
	return false
}

func branchContextCompatible(a, b branchContext) bool {
	for key, valueA := range a {
		if valueB, ok := b[key]; ok && valueB != valueA {
			return false
		}
	}
	for key, valueB := range b {
		if valueA, ok := a[key]; ok && valueA != valueB {
			return false
		}
	}
	return true
}

func cloneBranchContext(source branchContext) branchContext {
	if len(source) == 0 {
		return branchContext{}
	}
	clone := make(branchContext, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}

func serializeBranchContext(context branchContext) string {
	if len(context) == 0 {
		return ""
	}
	keys := make([]string, 0, len(context))
	for key := range context {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	for index, key := range keys {
		if index > 0 {
			builder.WriteByte('\x1f')
		}
		builder.WriteString(key)
		builder.WriteByte('\x1e')
		builder.WriteString(context[key])
	}
	return builder.String()
}

func parseBranchContext(signature string) branchContext {
	context := branchContext{}
	if signature == "" {
		return context
	}
	for _, pair := range strings.Split(signature, "\x1f") {
		key, value, found := strings.Cut(pair, "\x1e")
		if !found {
			continue
		}
		context[key] = value
	}
	return context
}

func (s *Service) validateAgentConfig(config model.AgentConfig) error {
	if config.Provider == "" {
		return fmt.Errorf("provider is required")
	}
	if config.ModelID == "" {
		return fmt.Errorf("model_id is required")
	}
	if config.Temperature < 0 {
		return fmt.Errorf("temperature must not be negative")
	}
	if config.StructuredOutput.Enabled {
		if config.StructuredOutput.Schema.Type != "map" || len(config.StructuredOutput.Schema.Properties) == 0 {
			return fmt.Errorf("structured_output.schema must be a map with at least one property")
		}
		if err := validateValueSchema(config.StructuredOutput.Schema, 0); err != nil {
			return fmt.Errorf("structured_output.schema: %w", err)
		}
	}
	if s.modelValidator != nil {
		if err := s.modelValidator.ValidateSelection(config.Provider, config.ModelID, config.Temperature, config.Parameters); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) toDTO(definition *model.AgentDefinition) *dto.AgentDefinition {
	data, err := json.Marshal(definition)
	if err != nil {
		panic(err)
	}
	var result dto.AgentDefinition
	if err := json.Unmarshal(data, &result); err != nil {
		panic(err)
	}
	return &result
}

func (s *Service) toModel(definition dto.AgentDefinition) model.AgentDefinition {
	data, err := json.Marshal(definition)
	if err != nil {
		panic(err)
	}
	var result model.AgentDefinition
	if err := json.Unmarshal(data, &result); err != nil {
		panic(err)
	}
	return result
}

func toVersion(record model.DefinitionRecord) dto.Version {
	return dto.Version{
		RecordID:    record.RecordID,
		AgentUID:    record.AgentUID,
		AgentID:     record.AgentID,
		State:       record.State,
		PublishedAt: record.PublishedAt,
		ArchivedAt:  record.ArchivedAt,
	}
}
