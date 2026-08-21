package repo

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"ontofly/internal/session/model"
	"ontofly/internal/tenancy"
)

const sessionTTL = 24 * time.Hour

type MySQLRepository struct {
	db *sql.DB
}

func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

func (r *MySQLRepository) ListMessages(ctx context.Context, sessionID string) ([]model.Message, error) {
	scope, err := requireSessionScope(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT
    id, session_id, organization_id, user_id, conversation_type,
    conversation_id, run_id, agent_uid, role, content, tool_calls,
    expires_at, created_at
FROM session_messages
WHERE session_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP(6))
ORDER BY created_at ASC, id ASC`,
		sessionID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return nil, fmt.Errorf("query session messages: %w", err)
	}
	defer rows.Close()
	var messages []model.Message
	for rows.Next() {
		var message model.Message
		if err := rows.Scan(
			&message.ID, &message.SessionID, &message.OrganizationID, &message.UserID,
			&message.ConversationType, &message.ConversationID, &message.RunID,
			&message.AgentUID, &message.Role, &message.Content, &message.ToolCalls,
			&message.ExpiresAt, &message.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan session message: %w", err)
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

func (r *MySQLRepository) AppendMessage(ctx context.Context, message model.Message) (model.Message, error) {
	scope, err := requireSessionScope(ctx, message.SessionID)
	if err != nil {
		return model.Message{}, err
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	expiresAt := message.CreatedAt.Add(sessionTTL)
	result, err := r.db.ExecContext(ctx, `
INSERT INTO session_messages (
    session_id, organization_id, user_id, conversation_type,
    conversation_id, run_id, agent_uid, role, content, tool_calls,
    expires_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		message.SessionID, scope.OrganizationID, scope.UserID, scope.ConversationType,
		scope.ConversationID, scope.RunID, scope.AgentUID, message.Role,
		message.Content, message.ToolCalls, expiresAt, message.CreatedAt)
	if err != nil {
		return model.Message{}, fmt.Errorf("insert session message: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return model.Message{}, fmt.Errorf("read session message id: %w", err)
	}
	message.ID = id
	message.OrganizationID = scope.OrganizationID
	message.UserID = scope.UserID
	message.ConversationType = scope.ConversationType
	message.ConversationID = scope.ConversationID
	message.RunID = scope.RunID
	message.AgentUID = scope.AgentUID
	message.ExpiresAt = &expiresAt
	return message, nil
}

func requireSessionScope(ctx context.Context, sessionID string) (tenancy.RunScope, error) {
	scope, err := tenancy.RequireRunScope(ctx)
	if err != nil {
		return tenancy.RunScope{}, err
	}
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(sessionID) != scope.SessionID {
		return tenancy.RunScope{}, tenancy.ErrNotFound
	}
	return scope, nil
}
