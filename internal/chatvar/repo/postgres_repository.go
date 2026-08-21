// Package repo implements conversation variable persistence.
package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"ontofly/internal/chatvar/model"
)

const postgresVariableTTL = 24 * time.Hour

// PostgresRepository persists conversation variables in Postgres, keyed by
// (session_id, name) with last-write-wins upserts.
type PostgresRepository struct {
	db *sql.DB
}

// NewPostgresRepository creates a Postgres-backed conversation variable repo.
func NewPostgresRepository(db *sql.DB) *PostgresRepository {
	return &PostgresRepository{db: db}
}

// Migrate creates the chat_variables table when it does not exist.
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	const query = `
CREATE TABLE IF NOT EXISTS chat_variables (
	organization_id TEXT NOT NULL DEFAULT '',
	user_id TEXT NOT NULL DEFAULT '',
	session_id TEXT NOT NULL,
	conversation_type TEXT NOT NULL DEFAULT '',
	conversation_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	value JSONB NOT NULL,
	expires_at TIMESTAMPTZ NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	PRIMARY KEY (organization_id, user_id, session_id, name)
);
ALTER TABLE chat_variables
	ADD COLUMN IF NOT EXISTS organization_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS user_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS conversation_type TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS conversation_id TEXT NOT NULL DEFAULT '',
	ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NULL;
ALTER TABLE chat_variables DROP CONSTRAINT IF EXISTS chat_variables_pkey;
ALTER TABLE chat_variables
	ADD PRIMARY KEY (organization_id, user_id, session_id, name);
CREATE INDEX IF NOT EXISTS idx_chat_variables_scope
	ON chat_variables(organization_id, user_id, session_id, name);
CREATE INDEX IF NOT EXISTS idx_chat_variables_expiry
	ON chat_variables(expires_at, session_id);
`
	if _, err := r.db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("migrate chat variables: %w", err)
	}
	return nil
}

// List returns the current value of every variable for one session.
func (r *PostgresRepository) List(ctx context.Context, sessionID string) ([]model.ChatVariable, error) {
	scope, err := requireVariableScope(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	const query = `
SELECT
	session_id, organization_id, user_id, conversation_type,
	conversation_id, name, value, expires_at, updated_at
FROM chat_variables
WHERE session_id = $1
  AND organization_id = $2
  AND user_id = $3
  AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP)
ORDER BY name ASC
`
	rows, err := r.db.QueryContext(ctx, query, sessionID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return nil, fmt.Errorf("query chat variables: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			_ = closeErr
		}
	}()

	variables := []model.ChatVariable{}
	for rows.Next() {
		var (
			variable model.ChatVariable
			raw      []byte
		)
		if err := rows.Scan(
			&variable.SessionID, &variable.OrganizationID, &variable.UserID,
			&variable.ConversationType, &variable.ConversationID,
			&variable.Name, &raw, &variable.ExpiresAt, &variable.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan chat variable: %w", err)
		}
		if err := json.Unmarshal(raw, &variable.Value); err != nil {
			return nil, fmt.Errorf("decode chat variable value: %w", err)
		}
		variables = append(variables, variable)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chat variables: %w", err)
	}
	return variables, nil
}

// Upsert stores or overwrites one conversation variable.
func (r *PostgresRepository) Upsert(ctx context.Context, variable model.ChatVariable) error {
	scope, err := requireVariableScope(ctx, variable.SessionID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(variable.Value)
	if err != nil {
		return fmt.Errorf("encode chat variable value: %w", err)
	}
	expiresAt := time.Now().UTC().Add(postgresVariableTTL)
	const query = `
INSERT INTO chat_variables(
	organization_id, user_id, conversation_type, conversation_id,
	session_id, name, value, expires_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (organization_id, user_id, session_id, name) DO UPDATE
SET conversation_type = EXCLUDED.conversation_type,
	conversation_id = EXCLUDED.conversation_id,
	value = EXCLUDED.value,
	expires_at = EXCLUDED.expires_at,
	updated_at = CURRENT_TIMESTAMP
`
	if _, err := r.db.ExecContext(
		ctx, query, scope.OrganizationID, scope.UserID, scope.ConversationType,
		scope.ConversationID, variable.SessionID, variable.Name, raw, expiresAt,
	); err != nil {
		return fmt.Errorf("upsert chat variable: %w", err)
	}
	return nil
}

// Replace overwrites the variable set for one session inside a transaction.
func (r *PostgresRepository) Replace(ctx context.Context, sessionID string, variables []model.ChatVariable) error {
	scope, err := requireVariableScope(ctx, sessionID)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin chat variable tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
DELETE FROM chat_variables
WHERE organization_id = $1 AND user_id = $2 AND session_id = $3`,
		scope.OrganizationID, scope.UserID, sessionID,
	); err != nil {
		return fmt.Errorf("clear chat variables: %w", err)
	}

	const query = `
INSERT INTO chat_variables(
	organization_id, user_id, conversation_type, conversation_id,
	session_id, name, value, expires_at, updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (organization_id, user_id, session_id, name) DO UPDATE
SET conversation_type = EXCLUDED.conversation_type,
	conversation_id = EXCLUDED.conversation_id,
	value = EXCLUDED.value,
	expires_at = EXCLUDED.expires_at,
	updated_at = EXCLUDED.updated_at
`
	now := time.Now().UTC()
	expiresAt := now.Add(postgresVariableTTL)
	for _, variable := range variables {
		raw, err := json.Marshal(variable.Value)
		if err != nil {
			return fmt.Errorf("encode chat variable value: %w", err)
		}
		if _, err := tx.ExecContext(
			ctx, query, scope.OrganizationID, scope.UserID, scope.ConversationType,
			scope.ConversationID, sessionID, variable.Name, raw, expiresAt, now,
		); err != nil {
			return fmt.Errorf("replace chat variable: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit chat variable tx: %w", err)
	}
	return nil
}
