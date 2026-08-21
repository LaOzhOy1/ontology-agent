// Package model defines durable Builder conversation records.
package model

import "time"

import chatmodel "ontofly/internal/chat/model"

const (
	ThreadStatusActive   = "active"
	ThreadStatusArchived = "archived"
)

type Thread struct {
	ID             uint64
	ThreadID       string
	OrganizationID string
	UserID         string
	TargetAgentUID string
	Title          string
	Status         string
	LastRunID      string
	LastMessageAt  *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ArchivedAt     *time.Time
	LockVersion    uint64
}

type Turn struct {
	ID           uint64
	TurnUID      string
	ThreadID     string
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

type ThreadCursor struct {
	UpdatedAt time.Time
	ID        uint64
}

type TurnCursor struct {
	CreatedAt time.Time
	ID        uint64
}

type PreparedRun struct {
	Thread        Thread
	Run           chatmodel.Run
	UserTurn      Turn
	AssistantTurn Turn
	Idempotent    bool
}
