// Package model defines observability data structures.
package model

import "time"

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
)

// Event is the structured SSE payload emitted for each node execution update.
type Event struct {
	RunID      string      `json:"run_id"`
	AgentID    string      `json:"agent_id,omitempty"`
	NodeID     string      `json:"node_id"`
	NodeType   string      `json:"node_type"`
	Status     EventStatus `json:"status"`
	Timestamp  time.Time   `json:"timestamp"`
	Input      any         `json:"input,omitempty"`
	Output     any         `json:"output,omitempty"`
	Process    any         `json:"process,omitempty"`
	Error      string      `json:"error,omitempty"`
	DurationMS int64       `json:"duration_ms"`
}
