// Package model defines conversation variable persistence models.
package model

import "time"

// ChatVariable stores one conversation-scoped variable. Conversation variables
// persist across runs of the same session, unlike run-scoped node outputs.
type ChatVariable struct {
	SessionID        string     `json:"session_id"`
	OrganizationID   string     `json:"organization_id,omitempty"`
	UserID           string     `json:"user_id,omitempty"`
	ConversationType string     `json:"conversation_type,omitempty"`
	ConversationID   string     `json:"conversation_id,omitempty"`
	Name             string     `json:"name"`
	Value            any        `json:"value"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
}
