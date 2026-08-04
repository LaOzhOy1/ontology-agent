// Package service provides session memory operations.
package service

import (
	"context"
	"fmt"
	"strings"

	"ontofly/internal/session/dto"
	"ontofly/internal/session/model"
)

// MessageRepository persists and reads session messages.
type MessageRepository interface {
	ListMessages(ctx context.Context, sessionID string) ([]model.Message, error)
	AppendMessage(ctx context.Context, message model.Message) (model.Message, error)
}

// Service coordinates session memory reads and writes.
type Service struct {
	repo MessageRepository
}

// New creates a session memory service.
func New(repo MessageRepository) *Service {
	return &Service{
		repo: repo,
	}
}

// ListMessages returns all stored messages for a session in creation order.
func (s *Service) ListMessages(ctx context.Context, sessionID string) ([]dto.Message, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	messages, err := s.repo.ListMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list session messages: %w", err)
	}
	return toDTOList(messages), nil
}

// AppendMessage stores one user or assistant message.
func (s *Service) AppendMessage(ctx context.Context, request dto.AppendMessageRequest) (*dto.Message, error) {
	if strings.TrimSpace(request.SessionID) == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if request.Role != model.RoleUser && request.Role != model.RoleAssistant {
		return nil, fmt.Errorf("unsupported message role %q", request.Role)
	}
	message, err := s.repo.AppendMessage(ctx, model.Message{
		SessionID: strings.TrimSpace(request.SessionID),
		Role:      request.Role,
		Content:   request.Content,
		ToolCalls: request.ToolCalls,
	})
	if err != nil {
		return nil, fmt.Errorf("append session message: %w", err)
	}
	result := toDTO(message)
	return &result, nil
}

func toDTOList(messages []model.Message) []dto.Message {
	result := make([]dto.Message, 0, len(messages))
	for _, message := range messages {
		result = append(result, toDTO(message))
	}
	return result
}

func toDTO(message model.Message) dto.Message {
	return dto.Message{
		ID:        message.ID,
		SessionID: message.SessionID,
		Role:      message.Role,
		Content:   message.Content,
		ToolCalls: message.ToolCalls,
		CreatedAt: message.CreatedAt,
	}
}
