// Package service provides conversation variable operations.
package service

import (
	"context"
	"fmt"
	"strings"

	"ontofly/internal/chatvar/model"
)

// Repository persists and reads conversation variables.
type Repository interface {
	List(ctx context.Context, sessionID string) ([]model.ChatVariable, error)
	Upsert(ctx context.Context, variable model.ChatVariable) error
	Replace(ctx context.Context, sessionID string, variables []model.ChatVariable) error
}

// Service coordinates conversation variable reads and writes.
type Service struct {
	repo Repository
}

// New creates a conversation variable service.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// Load returns all conversation variables for a session as a name→value map.
// An empty session id yields an empty map so callers can run without memory.
func (s *Service) Load(ctx context.Context, sessionID string) (map[string]any, error) {
	if strings.TrimSpace(sessionID) == "" {
		return map[string]any{}, nil
	}
	variables, err := s.repo.List(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load chat variables: %w", err)
	}
	result := make(map[string]any, len(variables))
	for _, variable := range variables {
		result[variable.Name] = variable.Value
	}
	return result, nil
}

// Save overwrites the conversation variable set for a session. Empty session
// ids are ignored so single-node debugging without a session is a no-op.
func (s *Service) Save(ctx context.Context, sessionID string, values map[string]any) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	variables := make([]model.ChatVariable, 0, len(values))
	for name, value := range values {
		variables = append(variables, model.ChatVariable{Name: name, Value: value})
	}
	if err := s.repo.Replace(ctx, sessionID, variables); err != nil {
		return fmt.Errorf("save chat variables: %w", err)
	}
	return nil
}
