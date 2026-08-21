// Package model defines observability data structures.
package model

import (
	"time"

	agentrundto "ontofly/internal/agentrun/dto"
)

// EventStatus describes a node execution lifecycle state.
type EventStatus string

const (
	// EventStatusStarted means a node has started executing.
	EventStatusStarted EventStatus = "started"
	// EventStatusCompleted means a node finished successfully.
	EventStatusCompleted EventStatus = "completed"
	// EventStatusFailed means a node finished with an error.
	EventStatusFailed EventStatus = "failed"
	// EventStatusWaitingHuman means a node paused for human input (HITL).
	EventStatusWaitingHuman EventStatus = "waiting_human"
	// EventStatusStreaming means a transient model text fragment is available.
	EventStatusStreaming EventStatus = "streaming"
)

// Event is the structured SSE payload emitted for each node execution update.
type Event struct {
	Type             string      `json:"type,omitempty"`
	RunID            string      `json:"run_id"`
	OrganizationID   string      `json:"organization_id,omitempty"`
	UserID           string      `json:"user_id,omitempty"`
	ConversationType string      `json:"conversation_type,omitempty"`
	ConversationID   string      `json:"conversation_id,omitempty"`
	AgentID          string      `json:"agent_id,omitempty"`
	AgentUID         string      `json:"agent_uid,omitempty"`
	NodeID           string      `json:"node_id"`
	NodeType         string      `json:"node_type"`
	Status           EventStatus `json:"status"`
	Timestamp        time.Time   `json:"timestamp"`
	Input            any         `json:"input,omitempty"`
	Output           any         `json:"output,omitempty"`
	Process          any         `json:"process,omitempty"`
	Error            string      `json:"error,omitempty"`
	DurationMS       int64       `json:"duration_ms"`
	Delta            string      `json:"delta,omitempty"`
	// Todos carries the full checklist snapshot on transient todo_update events.
	Todos []agentrundto.TodoItem `json:"todos,omitempty"`
}
