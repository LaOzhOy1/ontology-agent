// Package dto defines the public Chat API contract.
package dto

import (
	"encoding/json"
	"time"

	workflowdto "ontofly/internal/workflow/dto"
)

type CreateChatRequest struct {
	AgentID string `json:"agent_id"`
	Title   string `json:"title,omitempty"`
}

type SendMessageRequest struct {
	Content         string         `json:"content"`
	ClientRequestID string         `json:"client_request_id"`
	Variables       map[string]any `json:"variables,omitempty"`
}

type ResumeRunRequest struct {
	HumanInput string                  `json:"human_input"`
	Option     workflowdto.HumanOption `json:"option,omitempty"`
}

type Chat struct {
	ChatID        string     `json:"chat_id"`
	AgentUID      string     `json:"agent_uid"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	LastRunID     string     `json:"last_run_id,omitempty"`
	LastMessageAt *time.Time `json:"last_message_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type Message struct {
	MessageID    string          `json:"message_id"`
	RunID        string          `json:"run_id,omitempty"`
	Role         string          `json:"role"`
	Status       string          `json:"status"`
	Content      string          `json:"content"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	ErrorCode    string          `json:"error_code,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type ChatPage struct {
	Chats      []Chat `json:"chats"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type MessagePage struct {
	Messages   []Message `json:"messages"`
	NextBefore string    `json:"next_before,omitempty"`
}

// StreamEvent is the stable Chat SSE envelope. WorkflowEvent is present on
// non-terminal engine updates and intentionally retains the engine's internal
// Run ID only inside that nested payload.
type StreamEvent struct {
	Type           string `json:"type"`
	RunID          string `json:"run_id"`
	MessageID      string `json:"message_id,omitempty"`
	ConversationID string `json:"conversation_id"`
	Status         string `json:"status,omitempty"`
	Content        string `json:"content,omitempty"`
	ErrorCode      string `json:"error_code,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
	WorkflowEvent  any    `json:"workflow_event,omitempty"`
}
