// Package service registers and dispatches Skills.
package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ontofly/internal/skill/dto"
	"ontofly/internal/skill/model"
)

// Handler executes one Skill.
type Handler interface {
	Execute(ctx context.Context, arguments map[string]any, runtime dto.RuntimeContext) (model.Result, error)
}

// ProxyHandler forwards Skill execution to an external service.
type ProxyHandler interface {
	Handler
}

// Service stores Skill metadata and dispatches calls to handlers.
type Service struct {
	skills   map[string]model.Skill
	tools    map[string]model.Tool
	handlers map[string]Handler
}

// IDs returns the stable identifiers registered in this Skill service.
func (s *Service) IDs() []string {
	result := make([]string, 0, len(s.skills))
	for id := range s.skills {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}

// New creates a Skill service.
func New(skills []model.Skill, handlers map[string]Handler) *Service {
	byName := make(map[string]model.Skill, len(skills))
	tools := map[string]model.Tool{}
	for _, skill := range skills {
		byName[skill.Name] = skill
		for _, tool := range skill.Tools {
			tools[tool.Name] = tool
		}
	}
	return &Service{
		skills:   byName,
		tools:    tools,
		handlers: handlers,
	}
}

// NewDefault creates the production ontology-query Skill registry.
func NewDefault() *Service {
	return NewOntologyQuery(OntologyToolConfigFromEnv())
}

// ListAllowed returns Skill definitions filtered by Agent binding.
func (s *Service) ListAllowed(ctx context.Context, allowedSkillIDs []string) ([]dto.Skill, error) {
	_ = ctx
	result := []dto.Skill{}
	seen := map[string]bool{}
	for _, skillID := range allowedSkillIDs {
		skill, ok := s.skills[skillID]
		if !ok {
			return nil, fmt.Errorf("skill %q not found", skillID)
		}
		for _, tool := range skill.Tools {
			if seen[tool.Name] {
				continue
			}
			seen[tool.Name] = true
			result = append(result, dto.Skill{
				Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters,
			})
		}
	}
	return result, nil
}

// InstructionsAllowed returns the guidance injected for the bound Skill bundles.
func (s *Service) InstructionsAllowed(ctx context.Context, allowedSkillIDs []string) (string, error) {
	_ = ctx
	parts := []string{}
	for _, skillID := range allowedSkillIDs {
		skill, ok := s.skills[skillID]
		if !ok {
			return "", fmt.Errorf("skill %q not found", skillID)
		}
		if instructions := strings.TrimSpace(skill.Instructions); instructions != "" {
			parts = append(parts, instructions)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// Dispatch executes one allowed Skill by name.
func (s *Service) Dispatch(ctx context.Context, request dto.DispatchRequest) (*dto.DispatchResponse, error) {
	if !s.toolAllowed(request.AllowedSkillIDs, request.Name) {
		return nil, fmt.Errorf("skill %q is not bound to this agent", request.Name)
	}
	tool, ok := s.tools[request.Name]
	if !ok {
		return nil, fmt.Errorf("tool %q not found", request.Name)
	}
	handler, ok := s.handlers[tool.HandlerRef]
	if !ok {
		return nil, fmt.Errorf("handler %q not found", tool.HandlerRef)
	}
	result, err := handler.Execute(ctx, request.Arguments, request.Runtime)
	if err != nil {
		return nil, err
	}
	return &dto.DispatchResponse{
		Content:      result.Content,
		Data:         result.Data,
		NeedsHuman:   result.NeedsHuman,
		HumanPrompt:  result.HumanPrompt,
		HumanOptions: toDTOHumanOptions(result.HumanOptions),
	}, nil
}

// Debug executes a registered tool directly for the editor's tool-debug panel.
// It still uses the same handler and runtime validation as normal Agent calls;
// the caller only bypasses model tool selection, never the tool safety gates.
func (s *Service) Debug(ctx context.Context, name string, arguments map[string]any, runtime dto.RuntimeContext) (*dto.DispatchResponse, error) {
	tool, ok := s.tools[name]
	if !ok {
		return nil, fmt.Errorf("tool %q not found", name)
	}
	handler, ok := s.handlers[tool.HandlerRef]
	if !ok {
		return nil, fmt.Errorf("handler %q not found", tool.HandlerRef)
	}
	result, err := handler.Execute(ctx, arguments, runtime)
	if err != nil {
		return nil, err
	}
	return &dto.DispatchResponse{Content: result.Content, Data: result.Data, NeedsHuman: result.NeedsHuman, HumanPrompt: result.HumanPrompt, HumanOptions: toDTOHumanOptions(result.HumanOptions)}, nil
}

func toDTOHumanOptions(options []model.HumanOption) []dto.HumanOption {
	if len(options) == 0 {
		return nil
	}
	result := make([]dto.HumanOption, len(options))
	for i, option := range options {
		result[i] = dto.HumanOption{ID: option.ID, Label: option.Label, Value: option.Value, AllowTextInput: option.AllowTextInput}
	}
	return result
}

func (s *Service) toolAllowed(skillIDs []string, toolName string) bool {
	for _, skillID := range skillIDs {
		for _, tool := range s.skills[skillID].Tools {
			if tool.Name == toolName {
				return true
			}
		}
	}
	return false
}
