// Package dto defines observability transfer objects.
package dto

import (
	"time"

	"ontofly/internal/observability/model"
)

// TraceEvent is one node-level execution trace row.
type TraceEvent struct {
	RunID            string            `json:"run_id"`
	OrganizationID   string            `json:"organization_id,omitempty"`
	UserID           string            `json:"user_id,omitempty"`
	ConversationType string            `json:"conversation_type,omitempty"`
	ConversationID   string            `json:"conversation_id,omitempty"`
	AgentID          string            `json:"agent_id,omitempty"`
	AgentUID         string            `json:"agent_uid,omitempty"`
	NodeID           string            `json:"node_id"`
	NodeType         string            `json:"node_type"`
	Status           model.EventStatus `json:"status"`
	Timestamp        time.Time         `json:"timestamp"`
	Input            any               `json:"input,omitempty"`
	Output           any               `json:"output,omitempty"`
	Process          any               `json:"process,omitempty"`
	Error            string            `json:"error,omitempty"`
	DurationMS       int64             `json:"duration_ms"`
}

// RunQuery contains the supported filters for the run log list.
type RunQuery struct {
	OrganizationID string
	AgentID        string
	RunID          string
	NodeID         string
	Status         string
	StartAt        *time.Time
	EndAt          *time.Time
	Page           int
	PageSize       int
}

// RunSummary is the run-level projection built from node trace events.
type RunSummary struct {
	RunID            string     `json:"run_id"`
	OrganizationID   string     `json:"organization_id,omitempty"`
	UserID           string     `json:"user_id,omitempty"`
	ConversationType string     `json:"conversation_type,omitempty"`
	ConversationID   string     `json:"conversation_id,omitempty"`
	AgentID          string     `json:"agent_id,omitempty"`
	AgentUID         string     `json:"agent_uid,omitempty"`
	Status           string     `json:"status"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
	DurationMS       int64      `json:"duration_ms"`
	NodeCount        int        `json:"node_count"`
	FailedNodeID     string     `json:"failed_node_id,omitempty"`
	Input            any        `json:"input,omitempty"`
	Output           any        `json:"output,omitempty"`
}

// RunList is one page of matching run log summaries.
type RunList struct {
	Runs     []RunSummary `json:"runs"`
	Total    int          `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
}

// RunDetail combines one run summary and its ordered node trace.
type RunDetail struct {
	Run    RunSummary   `json:"run"`
	Events []TraceEvent `json:"events"`
}
