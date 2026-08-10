// Package model defines conversation variable persistence models.
package model

import "time"

// ChatVariable stores one conversation-scoped variable. Conversation variables
// persist across runs of the same session, unlike run-scoped node outputs.
type ChatVariable struct {
	SessionID string    `json:"session_id"`
	Name      string    `json:"name"`
	Value     any       `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}
