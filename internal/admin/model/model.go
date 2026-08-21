// Package model defines administrative read models.
package model

import (
	"encoding/json"
	"time"
)

type Agent struct {
	ID             uint64    `json:"-"`
	AgentUID       string    `json:"agent_uid"`
	AgentKey       string    `json:"agent_key"`
	OwnerID        string    `json:"owner_id"`
	OrganizationID string    `json:"organization_id"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Conversation struct {
	ID               uint64     `json:"-"`
	ConversationID   string     `json:"conversation_id"`
	ConversationType string     `json:"conversation_type"`
	OrganizationID   string     `json:"organization_id"`
	UserID           string     `json:"user_id"`
	AgentUID         string     `json:"agent_uid,omitempty"`
	Status           string     `json:"status"`
	LastRunID        string     `json:"last_run_id,omitempty"`
	LastMessageAt    *time.Time `json:"last_message_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type AuditEvent struct {
	ID             uint64          `json:"-"`
	EventID        string          `json:"event_id"`
	OrganizationID string          `json:"organization_id"`
	ActorUserID    string          `json:"actor_user_id"`
	ActorRole      string          `json:"actor_role"`
	Action         string          `json:"action"`
	ResourceType   string          `json:"resource_type"`
	ResourceID     string          `json:"resource_id"`
	Result         string          `json:"result"`
	RequestID      string          `json:"request_id,omitempty"`
	Metadata       json.RawMessage `json:"metadata,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

type Query struct {
	OrganizationID string
	Action         string
	ResourceType   string
	ResourceID     string
	BeforeID       uint64
	Limit          int
}

type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}
