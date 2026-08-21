// Package model defines persisted Agent DSL structures.
package model

import "time"

const (
	// DefinitionStateDraft identifies the editable draft record.
	DefinitionStateDraft = "draft"
	// DefinitionStatePublished identifies the active runtime record.
	DefinitionStatePublished = "published"
	// DefinitionStateArchived identifies a historical published record.
	DefinitionStateArchived = "archived"
)

// DefinitionRecord stores one draft, published, or archived Agent definition.
type DefinitionRecord struct {
	RecordID    string
	AgentUID    string
	AgentID     string
	State       string
	DSLContent  AgentDefinition
	PublishedAt *time.Time
	ArchivedAt  *time.Time
}

// AgentSummary aggregates one Agent's records for the space listing.
type AgentSummary struct {
	AgentUID       string
	AgentID        string
	State          string
	NodeCount      int
	AgentNodeCount int
	HasDraft       bool
	HasPublished   bool
	PublishedAt    *time.Time
}
