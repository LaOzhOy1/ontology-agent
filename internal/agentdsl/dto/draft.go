// Package dto defines Agent DSL service transfer objects.
package dto

import "time"

// UpdateDraftRequest updates an Agent draft definition.
type UpdateDraftRequest struct {
	Definition AgentDefinition `json:"definition"`
}

// CreateAgentRequest creates one user-owned Agent draft.
type CreateAgentRequest struct {
	AgentKey   string          `json:"agent_key"`
	Definition AgentDefinition `json:"definition"`
}

// Version describes one stored Agent definition version.
type Version struct {
	RecordID    string     `json:"record_id"`
	AgentUID    string     `json:"agent_uid,omitempty"`
	AgentID     string     `json:"agent_id"`
	State       string     `json:"state"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	ArchivedAt  *time.Time `json:"archived_at,omitempty"`
}

// RollbackRequest selects an archived version to copy back into draft.
type RollbackRequest struct {
	RecordID string `json:"record_id"`
}

// AgentSummary describes one Agent in the space listing.
type AgentSummary struct {
	AgentUID       string     `json:"agent_uid,omitempty"`
	AgentID        string     `json:"agent_id"`
	State          string     `json:"state"`
	NodeCount      int        `json:"node_count"`
	AgentNodeCount int        `json:"agent_node_count"`
	HasDraft       bool       `json:"has_draft"`
	HasPublished   bool       `json:"has_published"`
	PublishedAt    *time.Time `json:"published_at,omitempty"`
}
