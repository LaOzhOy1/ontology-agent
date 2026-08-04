// Package dto defines session memory transfer objects.
package dto

import "time"

// Message is a session message returned to business services.
type Message struct {
	ID        int64     `json:"id"`
	SessionID string    `json:"session_id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	ToolCalls string    `json:"tool_calls,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AppendMessageRequest asks the session service to persist one message.
type AppendMessageRequest struct {
	SessionID string
	Role      string
	Content   string
	ToolCalls string
}
