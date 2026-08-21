// Package model defines tenant-scoped Chat persistence records.
package model

import "time"

const (
	ChatStatusActive   = "active"
	ChatStatusArchived = "archived"

	RunStatusQueued       = "queued"
	RunStatusRunning      = "running"
	RunStatusWaitingHuman = "waiting_human"
	RunStatusCompleted    = "completed"
	RunStatusFailed       = "failed"
	RunStatusInterrupted  = "interrupted"
)

// Chat is one durable user conversation with an Agent.
type Chat struct {
	ID             uint64
	ChatID         string
	OrganizationID string
	UserID         string
	AgentUID       string
	Title          string
	Status         string
	LastRunID      string
	LastMessageAt  *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ArchivedAt     *time.Time
	LockVersion    uint64
}

// Message is one user-visible Chat turn.
type Message struct {
	ID           uint64
	MessageUID   string
	ChatID       string
	RunID        string
	Role         string
	Status       string
	Content      string
	Metadata     []byte
	ErrorCode    string
	ErrorMessage string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Run records one reliable workflow execution.
type Run struct {
	RunID              string
	ConversationID     string
	OrganizationID     string
	UserID             string
	AgentUID           string
	Status             string
	ClientRequestID    string
	DefinitionRecordID uint64
	SessionID          string
	StartedAt          *time.Time
	CompletedAt        *time.Time
	ErrorCode          string
	ErrorMessage       string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// PreparedRun is the atomic result of accepting one user message.
type PreparedRun struct {
	Chat             Chat
	Run              Run
	UserMessage      Message
	AssistantMessage Message
	Idempotent       bool
}

// RunResult is the durable assistant result committed with a terminal or
// waiting-human Run transition.
type RunResult struct {
	Status       string
	Content      string
	Metadata     []byte
	ErrorCode    string
	ErrorMessage string
}

// ChatCursor is a stable keyset cursor for Chat lists.
type ChatCursor struct {
	UpdatedAt time.Time
	ID        uint64
}

// MessageCursor is a stable keyset cursor for message history.
type MessageCursor struct {
	CreatedAt time.Time
	ID        uint64
}
