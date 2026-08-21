// Package repo implements session message persistence.
package repo

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"ontofly/internal/session/model"
)

const postgresSessionTTL = 24 * time.Hour

// PostgresRepository persists session messages in Postgres.
type PostgresRepository struct {
	db *sql.DB
}

// NewPostgresRepository creates a Postgres-backed message repository.
func NewPostgresRepository(db *sql.DB) *PostgresRepository {
	return &PostgresRepository{
		db: db,
	}
}

// Migrate creates the session_messages table when it does not exist.
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	const query = `
CREATE TABLE IF NOT EXISTS session_messages (
	id BIGSERIAL PRIMARY KEY,
	session_id TEXT NOT NULL,
	organization_id TEXT NOT NULL DEFAULT '',
	user_id TEXT NOT NULL DEFAULT '',
	conversation_type TEXT NOT NULL DEFAULT '',
	conversation_id TEXT NOT NULL DEFAULT '',
	run_id TEXT NOT NULL DEFAULT '',
	agent_uid TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	tool_calls TEXT NOT NULL DEFAULT '',
	expires_at TIMESTAMPTZ NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE session_messages
	ADD COLUMN IF NOT EXISTS organization_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS user_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS conversation_type TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS conversation_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS run_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS agent_uid TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NULL;
CREATE INDEX IF NOT EXISTS idx_session_messages_scope
	ON session_messages(organization_id, user_id, session_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_session_messages_expiry
	ON session_messages(expires_at, id);
`
	if _, err := r.db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("migrate session messages: %w", err)
	}
	return nil
}

// ListMessages returns all messages for one session in creation order.
func (r *PostgresRepository) ListMessages(ctx context.Context, sessionID string) ([]model.Message, error) {
	scope, err := requireSessionScope(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	const query = `
SELECT
	id, session_id, organization_id, user_id, conversation_type,
	conversation_id, run_id, agent_uid, role, content, tool_calls,
	expires_at, created_at
FROM session_messages
WHERE session_id = $1
  AND organization_id = $2
  AND user_id = $3
  AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP)
ORDER BY created_at ASC, id ASC
`
	rows, err := r.db.QueryContext(ctx, query, sessionID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return nil, fmt.Errorf("query session messages: %w", err)
	}
	defer func() {
		closeErr := rows.Close()
		if closeErr != nil {
			_ = closeErr
		}
	}()

	messages := []model.Message{}
	for rows.Next() {
		var message model.Message
		if err := rows.Scan(
			&message.ID,
			&message.SessionID,
			&message.OrganizationID,
			&message.UserID,
			&message.ConversationType,
			&message.ConversationID,
			&message.RunID,
			&message.AgentUID,
			&message.Role,
			&message.Content,
			&message.ToolCalls,
			&message.ExpiresAt,
			&message.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan session message: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session messages: %w", err)
	}
	return messages, nil
}

// AppendMessage inserts one message and returns the stored row.
func (r *PostgresRepository) AppendMessage(ctx context.Context, message model.Message) (model.Message, error) {
	scope, err := requireSessionScope(ctx, message.SessionID)
	if err != nil {
		return model.Message{}, err
	}
	const query = `
INSERT INTO session_messages(
	session_id, organization_id, user_id, conversation_type, conversation_id,
	run_id, agent_uid, role, content, tool_calls, expires_at, created_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING
	id, session_id, organization_id, user_id, conversation_type,
	conversation_id, run_id, agent_uid, role, content, tool_calls,
	expires_at, created_at
`
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	expiresAt := message.CreatedAt.Add(postgresSessionTTL)
	var stored model.Message
	if err := r.db.QueryRowContext(
		ctx,
		query,
		message.SessionID,
		scope.OrganizationID,
		scope.UserID,
		scope.ConversationType,
		scope.ConversationID,
		scope.RunID,
		scope.AgentUID,
		message.Role,
		message.Content,
		message.ToolCalls,
		expiresAt,
		message.CreatedAt,
	).Scan(
		&stored.ID,
		&stored.SessionID,
		&stored.OrganizationID,
		&stored.UserID,
		&stored.ConversationType,
		&stored.ConversationID,
		&stored.RunID,
		&stored.AgentUID,
		&stored.Role,
		&stored.Content,
		&stored.ToolCalls,
		&stored.ExpiresAt,
		&stored.CreatedAt,
	); err != nil {
		return model.Message{}, fmt.Errorf("insert session message: %w", err)
	}
	return stored, nil
}
