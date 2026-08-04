// Package repo implements session message persistence.
package repo

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"ontofly/internal/session/model"
)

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
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	tool_calls TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_session_messages_session_created
	ON session_messages(session_id, created_at, id);
`
	if _, err := r.db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("migrate session messages: %w", err)
	}
	return nil
}

// ListMessages returns all messages for one session in creation order.
func (r *PostgresRepository) ListMessages(ctx context.Context, sessionID string) ([]model.Message, error) {
	const query = `
SELECT id, session_id, role, content, tool_calls, created_at
FROM session_messages
WHERE session_id = $1
ORDER BY created_at ASC, id ASC
`
	rows, err := r.db.QueryContext(ctx, query, sessionID)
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
			&message.Role,
			&message.Content,
			&message.ToolCalls,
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
	const query = `
INSERT INTO session_messages(session_id, role, content, tool_calls, created_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, session_id, role, content, tool_calls, created_at
`
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	var stored model.Message
	if err := r.db.QueryRowContext(
		ctx,
		query,
		message.SessionID,
		message.Role,
		message.Content,
		message.ToolCalls,
		message.CreatedAt,
	).Scan(
		&stored.ID,
		&stored.SessionID,
		&stored.Role,
		&stored.Content,
		&stored.ToolCalls,
		&stored.CreatedAt,
	); err != nil {
		return model.Message{}, fmt.Errorf("insert session message: %w", err)
	}
	return stored, nil
}
