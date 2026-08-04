// Package dto defines observability transfer objects.
package dto

import (
	"time"

	"ontofly/internal/observability/model"
)

// TraceEvent is one node-level execution trace row.
type TraceEvent struct {
	RunID      string            `json:"run_id"`
	NodeID     string            `json:"node_id"`
	NodeType   string            `json:"node_type"`
	Status     model.EventStatus `json:"status"`
	Timestamp  time.Time         `json:"timestamp"`
	Input      any               `json:"input,omitempty"`
	Output     any               `json:"output,omitempty"`
	Process    any               `json:"process,omitempty"`
	Error      string            `json:"error,omitempty"`
	DurationMS int64             `json:"duration_ms"`
}
