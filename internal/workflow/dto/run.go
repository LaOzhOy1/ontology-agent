// Package dto defines workflow HTTP and service transfer objects.
package dto

// RunRequest starts a workflow run or a single-node debug run.
type RunRequest struct {
	Input     any    `json:"input"`
	SessionID string `json:"session_id,omitempty"`
	// InputOverrides supplies values for a node's declared input variables by
	// name during single-node debug runs. When present for a binding, the value
	// is used directly instead of resolving the binding selector, which would
	// otherwise fail because upstream node outputs do not exist in isolation.
	InputOverrides map[string]any `json:"input_overrides,omitempty"`
}
