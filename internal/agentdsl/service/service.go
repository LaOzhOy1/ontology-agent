// Package service validates and exposes Agent DSL definitions.
package service

import (
	"context"
	"fmt"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/agentdsl/model"
)

// DefinitionRepository loads raw Agent DSL definitions.
type DefinitionRepository interface {
	GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error)
}

// DraftRepository manages draft, published, and archived Agent definitions.
type DraftRepository interface {
	GetDraft(ctx context.Context, agentID string) (*model.AgentDefinition, error)
	UpdateDraft(ctx context.Context, agentID string, definition model.AgentDefinition) error
	Publish(ctx context.Context, agentID string) (*model.DefinitionRecord, error)
	ListVersions(ctx context.Context, agentID string) ([]model.DefinitionRecord, error)
	Rollback(ctx context.Context, agentID string, recordID string) error
	ListAgents(ctx context.Context) ([]model.AgentSummary, error)
}

// ModelConfigValidator validates provider/model selections against the loaded
// provider manifests without coupling the DSL package to provider implementations.
type ModelConfigValidator interface {
	ValidateSelection(providerID string, modelID string, temperature float64) error
}

// Service provides validated Agent DSL documents to workflow execution.
type Service struct {
	repo           DefinitionRepository
	modelValidator ModelConfigValidator
}

// New creates an Agent DSL service.
func New(repo DefinitionRepository, validators ...ModelConfigValidator) *Service {
	service := &Service{repo: repo}
	if len(validators) > 0 {
		service.modelValidator = validators[0]
	}
	return service
}

// GetDefinition loads and validates an Agent DSL document.
func (s *Service) GetDefinition(ctx context.Context, agentID string) (*dto.AgentDefinition, error) {
	definition, err := s.repo.GetDefinition(ctx, agentID)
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
	definition, err := repo.GetDraft(ctx, agentID)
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
	if err := s.validate(&definition); err != nil {
		return nil, err
	}
	if err := repo.UpdateDraft(ctx, agentID, definition); err != nil {
		return nil, err
	}
	return s.toDTO(&definition), nil
}

// Publish archives the previous published DSL and promotes the current draft.
func (s *Service) Publish(ctx context.Context, agentID string) (*dto.Version, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	record, err := repo.Publish(ctx, agentID)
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
	records, err := repo.ListVersions(ctx, agentID)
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
	if err := repo.Rollback(ctx, agentID, request.RecordID); err != nil {
		return nil, err
	}
	return s.GetDraft(ctx, agentID)
}

// ListAgents returns per-agent summaries for the space listing.
func (s *Service) ListAgents(ctx context.Context) ([]dto.AgentSummary, error) {
	repo, err := s.draftRepo()
	if err != nil {
		return nil, err
	}
	summaries, err := repo.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]dto.AgentSummary, 0, len(summaries))
	for _, summary := range summaries {
		result = append(result, dto.AgentSummary{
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

func (s *Service) draftRepo() (DraftRepository, error) {
	repo, ok := s.repo.(DraftRepository)
	if !ok {
		return nil, fmt.Errorf("draft repository is not configured")
	}
	return repo, nil
}

func (s *Service) validate(definition *model.AgentDefinition) error {
	if definition == nil {
		return fmt.Errorf("agent definition is empty")
	}
	if definition.ID == "" {
		return fmt.Errorf("agent definition id is required")
	}
	if len(definition.Nodes) < 3 {
		return fmt.Errorf("workflow requires at least three nodes")
	}
	if len(definition.Edges) == 0 {
		return fmt.Errorf("workflow requires at least one edge")
	}
	if definition.Execution.FailureStrategy == "" {
		definition.Execution.FailureStrategy = model.FailureStrategyFailFast
	}
	if definition.Execution.FailureStrategy != model.FailureStrategyFailFast &&
		definition.Execution.FailureStrategy != model.FailureStrategyBestEffort {
		return fmt.Errorf("unsupported failure_strategy %q", definition.Execution.FailureStrategy)
	}

	nodeByID := make(map[string]model.Node, len(definition.Nodes))
	typeCount := map[model.NodeType]int{}
	for _, node := range definition.Nodes {
		if node.ID == "" {
			return fmt.Errorf("node id is required")
		}
		if _, exists := nodeByID[node.ID]; exists {
			return fmt.Errorf("duplicate node id %q", node.ID)
		}
		if node.Type != model.NodeTypeTrigger && node.Type != model.NodeTypeAgent && node.Type != model.NodeTypeEnd {
			return fmt.Errorf("unsupported node type %q", node.Type)
		}
		if node.Type == model.NodeTypeAgent {
			if err := s.validateAgentConfig(node.Config); err != nil {
				return fmt.Errorf("node %q config invalid: %w", node.ID, err)
			}
		}
		nodeByID[node.ID] = node
		typeCount[node.Type]++
	}
	if typeCount[model.NodeTypeTrigger] != 1 || typeCount[model.NodeTypeAgent] < 1 || typeCount[model.NodeTypeEnd] != 1 {
		return fmt.Errorf("workflow requires one trigger, at least one agent, and one end node")
	}

	for _, edge := range definition.Edges {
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
	}

	if err := s.validateHITLPlacement(definition); err != nil {
		return err
	}
	return nil
}

// validateHITLPlacement rejects HITL on any node that can run concurrently with
// another node. Two nodes are concurrent when neither is reachable from the
// other in the DAG; a HITL suspend point inside a parallel branch is disallowed
// by design, so this is caught at validation time rather than at runtime.
func (s *Service) validateHITLPlacement(definition *model.AgentDefinition) error {
	hasHITL := false
	for _, node := range definition.Nodes {
		if node.Type == model.NodeTypeAgent && node.Config.HITL {
			hasHITL = true
			break
		}
	}
	if !hasHITL {
		return nil
	}

	reachable := reachabilityClosure(definition)
	for _, node := range definition.Nodes {
		if node.Type != model.NodeTypeAgent || !node.Config.HITL {
			continue
		}
		for _, other := range definition.Nodes {
			if other.ID == node.ID {
				continue
			}
			if !reachable[node.ID][other.ID] && !reachable[other.ID][node.ID] {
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
	if s.modelValidator != nil {
		if err := s.modelValidator.ValidateSelection(config.Provider, config.ModelID, config.Temperature); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) toDTO(definition *model.AgentDefinition) *dto.AgentDefinition {
	nodes := make([]dto.Node, 0, len(definition.Nodes))
	for _, node := range definition.Nodes {
		nodes = append(nodes, dto.Node{
			ID:   node.ID,
			Type: dto.NodeType(node.Type),
			Config: dto.AgentConfig{
				Provider:         node.Config.Provider,
				ModelID:          node.Config.ModelID,
				SystemPrompt:     node.Config.SystemPrompt,
				Temperature:      node.Config.Temperature,
				SkillIDs:         append([]string(nil), node.Config.SkillIDs...),
				MCPServerIDs:     append([]string(nil), node.Config.MCPServerIDs...),
				MCPToolWhitelist: append([]string(nil), node.Config.MCPToolWhitelist...),
				HITL:             node.Config.HITL,
			},
		})
	}

	edges := make([]dto.Edge, 0, len(definition.Edges))
	for _, edge := range definition.Edges {
		edges = append(edges, dto.Edge{
			From: edge.From,
			To:   edge.To,
		})
	}

	return &dto.AgentDefinition{
		ID: definition.ID,
		Execution: dto.ExecutionConfig{
			FailureStrategy: dto.FailureStrategy(definition.Execution.FailureStrategy),
		},
		Nodes: nodes,
		Edges: edges,
	}
}

func (s *Service) toModel(definition dto.AgentDefinition) model.AgentDefinition {
	nodes := make([]model.Node, 0, len(definition.Nodes))
	for _, node := range definition.Nodes {
		nodes = append(nodes, model.Node{
			ID:   node.ID,
			Type: model.NodeType(node.Type),
			Config: model.AgentConfig{
				Provider:         node.Config.Provider,
				ModelID:          node.Config.ModelID,
				SystemPrompt:     node.Config.SystemPrompt,
				Temperature:      node.Config.Temperature,
				SkillIDs:         append([]string(nil), node.Config.SkillIDs...),
				MCPServerIDs:     append([]string(nil), node.Config.MCPServerIDs...),
				MCPToolWhitelist: append([]string(nil), node.Config.MCPToolWhitelist...),
				HITL:             node.Config.HITL,
			},
		})
	}
	edges := make([]model.Edge, 0, len(definition.Edges))
	for _, edge := range definition.Edges {
		edges = append(edges, model.Edge{
			From: edge.From,
			To:   edge.To,
		})
	}
	return model.AgentDefinition{
		ID: definition.ID,
		Execution: model.ExecutionConfig{
			FailureStrategy: model.FailureStrategy(definition.Execution.FailureStrategy),
		},
		Nodes: nodes,
		Edges: edges,
	}
}

func toVersion(record model.DefinitionRecord) dto.Version {
	return dto.Version{
		RecordID:    record.RecordID,
		AgentID:     record.AgentID,
		State:       record.State,
		PublishedAt: record.PublishedAt,
		ArchivedAt:  record.ArchivedAt,
	}
}
