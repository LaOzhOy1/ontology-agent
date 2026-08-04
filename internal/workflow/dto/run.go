// Package dto defines workflow HTTP and service transfer objects.
package dto

// RunRequest starts a workflow run or a single-node debug run.
type RunRequest struct {
	Input     any    `json:"input"`
	SessionID string `json:"session_id,omitempty"`
}
