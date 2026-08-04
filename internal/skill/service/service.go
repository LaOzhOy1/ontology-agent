// Package service registers and dispatches Skills.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"ontofly/internal/skill/dto"
	"ontofly/internal/skill/model"
)

// Handler executes one Skill.
type Handler interface {
	Execute(ctx context.Context, arguments map[string]any) (model.Result, error)
}

// ProxyHandler forwards Skill execution to an external service.
type ProxyHandler interface {
	Handler
}

// Service stores Skill metadata and dispatches calls to handlers.
type Service struct {
	skills   map[string]model.Skill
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
	for _, skill := range skills {
		byName[skill.Name] = skill
	}
	return &Service{
		skills:   byName,
		handlers: handlers,
	}
}

// NewDefault creates the built-in local Skill registry.
func NewDefault() *Service {
	return New([]model.Skill{
		{
			Name:        "current_time",
			Description: "Returns the current server time.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			HandlerRef: "local.current_time",
		},
		{
			Name:        "simple_calculator",
			Description: "Evaluates a simple arithmetic expression with two operands.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"expression": map[string]any{
						"type":        "string",
						"description": "Expression such as 2+3, 8-5, 4*6, or 9/3.",
					},
				},
				"required": []string{"expression"},
			},
			HandlerRef: "local.simple_calculator",
		},
		{
			Name:        "human_handoff",
			Description: "Pauses the run and asks a human to confirm or provide input before continuing.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prompt": map[string]any{
						"type":        "string",
						"description": "The question or confirmation shown to the human operator.",
					},
				},
			},
			HandlerRef: "local.human_handoff",
		},
	}, map[string]Handler{
		"local.current_time":       CurrentTimeHandler{},
		"local.simple_calculator":  SimpleCalculatorHandler{},
		"local.human_handoff":      HumanHandoffHandler{},
		"proxy.external.unhandled": ProxyPlaceholderHandler{},
	})
}

// ListAllowed returns Skill definitions filtered by Agent binding.
func (s *Service) ListAllowed(ctx context.Context, allowedSkillIDs []string) ([]dto.Skill, error) {
	_ = ctx
	result := []dto.Skill{}
	for _, name := range allowedSkillIDs {
		skill, ok := s.skills[name]
		if !ok {
			return nil, fmt.Errorf("skill %q not found", name)
		}
		result = append(result, dto.Skill{
			Name:        skill.Name,
			Description: skill.Description,
			Parameters:  skill.Parameters,
		})
	}
	return result, nil
}

// Dispatch executes one allowed Skill by name.
func (s *Service) Dispatch(ctx context.Context, request dto.DispatchRequest) (*dto.DispatchResponse, error) {
	if !contains(request.AllowedSkillIDs, request.Name) {
		return nil, fmt.Errorf("skill %q is not bound to this agent", request.Name)
	}
	skill, ok := s.skills[request.Name]
	if !ok {
		return nil, fmt.Errorf("skill %q not found", request.Name)
	}
	handler, ok := s.handlers[skill.HandlerRef]
	if !ok {
		return nil, fmt.Errorf("handler %q not found", skill.HandlerRef)
	}
	result, err := handler.Execute(ctx, request.Arguments)
	if err != nil {
		return nil, err
	}
	return &dto.DispatchResponse{
		Content:     result.Content,
		Data:        result.Data,
		NeedsHuman:  result.NeedsHuman,
		HumanPrompt: result.HumanPrompt,
	}, nil
}

// HumanHandoffHandler suspends the tool loop and requests human input (HITL).
type HumanHandoffHandler struct{}

// Execute returns a NeedsHuman result carrying the prompt shown to the operator.
func (h HumanHandoffHandler) Execute(ctx context.Context, arguments map[string]any) (model.Result, error) {
	_ = ctx
	prompt, _ := arguments["prompt"].(string)
	if strings.TrimSpace(prompt) == "" {
		prompt = "Human confirmation required to continue."
	}
	return model.Result{
		Content:     "waiting for human input: " + prompt,
		NeedsHuman:  true,
		HumanPrompt: prompt,
	}, nil
}

// CurrentTimeHandler returns the current server time.
type CurrentTimeHandler struct{}

// Execute returns the current time in RFC3339 format.
func (h CurrentTimeHandler) Execute(ctx context.Context, arguments map[string]any) (model.Result, error) {
	_ = ctx
	_ = arguments
	now := time.Now().UTC().Format(time.RFC3339)
	return model.Result{
		Content: now,
		Data: map[string]string{
			"time": now,
		},
	}, nil
}

// SimpleCalculatorHandler evaluates a basic binary arithmetic expression.
type SimpleCalculatorHandler struct{}

// Execute evaluates simple expressions like 2+3, 8-5, 4*6, or 9/3.
func (h SimpleCalculatorHandler) Execute(ctx context.Context, arguments map[string]any) (model.Result, error) {
	_ = ctx
	expression, ok := arguments["expression"].(string)
	if !ok || strings.TrimSpace(expression) == "" {
		return model.Result{}, fmt.Errorf("expression is required")
	}
	value, err := evaluateSimpleExpression(expression)
	if err != nil {
		return model.Result{}, err
	}
	encoded, err := json.Marshal(map[string]any{
		"expression": expression,
		"value":      value,
	})
	if err != nil {
		return model.Result{}, fmt.Errorf("encode calculator result: %w", err)
	}
	return model.Result{
		Content: string(encoded),
		Data: map[string]any{
			"expression": expression,
			"value":      value,
		},
	}, nil
}

// ProxyPlaceholderHandler is the external-service handler skeleton for later wiring.
type ProxyPlaceholderHandler struct{}

// Execute rejects calls until a concrete external service endpoint is configured.
func (h ProxyPlaceholderHandler) Execute(ctx context.Context, arguments map[string]any) (model.Result, error) {
	_ = ctx
	_ = arguments
	return model.Result{}, fmt.Errorf("proxy skill handler is not configured")
}

func contains(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func evaluateSimpleExpression(expression string) (float64, error) {
	clean := strings.ReplaceAll(expression, " ", "")
	for _, operator := range []string{"+", "-", "*", "/"} {
		index := strings.Index(clean[1:], operator)
		if index < 0 {
			continue
		}
		index++
		left, err := strconv.ParseFloat(clean[:index], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid left operand: %w", err)
		}
		right, err := strconv.ParseFloat(clean[index+1:], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid right operand: %w", err)
		}
		switch operator {
		case "+":
			return left + right, nil
		case "-":
			return left - right, nil
		case "*":
			return left * right, nil
		case "/":
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			return left / right, nil
		}
	}
	return 0, fmt.Errorf("unsupported expression %q", expression)
}
