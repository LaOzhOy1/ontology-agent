// Package model defines session memory persistence models.
package model

import "time"

const (
	// RoleUser identifies a user message.
	RoleUser = "user"
	// RoleAssistant identifies an assistant message.
	RoleAssistant = "assistant"
)

// Message stores one session message.
type Message struct {
	ID               int64
	SessionID        string
	OrganizationID   string
	UserID           string
	ConversationType string
	ConversationID   string
	RunID            string
	AgentUID         string
	Role             string
	Content          string
	ToolCalls        string
	ExpiresAt        *time.Time
	CreatedAt        time.Time
}
