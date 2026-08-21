// Package dto defines the public Builder Thread API contract.
package dto

import (
	"encoding/json"
	"time"

	chatdto "ontofly/internal/chat/dto"
	workflowdto "ontofly/internal/workflow/dto"
)

type CreateThreadRequest struct {
	TargetAgentID string `json:"target_agent_id,omitempty"`
	Title         string `json:"title,omitempty"`
}

type SendMessageRequest struct {
	Content         string `json:"content"`
	ClientRequestID string `json:"client_request_id"`
	OntologyID      string `json:"ontology_id,omitempty"`
}

type ResumeRunRequest struct {
	HumanInput string                  `json:"human_input"`
	Option     workflowdto.HumanOption `json:"option,omitempty"`
}

type Thread struct {
	ThreadID       string     `json:"thread_id"`
	TargetAgentUID string     `json:"target_agent_uid,omitempty"`
	Title          string     `json:"title"`
	Status         string     `json:"status"`
	LastRunID      string     `json:"last_run_id,omitempty"`
	LastMessageAt  *time.Time `json:"last_message_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type Turn struct {
	TurnID       string          `json:"turn_id"`
	RunID        string          `json:"run_id,omitempty"`
	Role         string          `json:"role"`
	Status       string          `json:"status"`
	Content      string          `json:"content"`
	Metadata     json.RawMessage `json:"metadata,omitempty"`
	ErrorCode    string          `json:"error_code,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type ThreadPage struct {
	Threads    []Thread `json:"threads"`
	NextCursor string   `json:"next_cursor,omitempty"`
}

type TurnPage struct {
	Turns      []Turn `json:"turns"`
	NextBefore string `json:"next_before,omitempty"`
}

type StreamEvent = chatdto.StreamEvent
