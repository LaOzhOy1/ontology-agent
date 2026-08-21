package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ontofly/internal/chatvar/model"
	"ontofly/internal/tenancy"
)

const variableTTL = 24 * time.Hour

type MySQLRepository struct {
	db *sql.DB
}

func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

func (r *MySQLRepository) List(ctx context.Context, sessionID string) ([]model.ChatVariable, error) {
	scope, err := requireVariableScope(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT
    session_id, organization_id, user_id, conversation_type,
    conversation_id, name, value, expires_at, updated_at
FROM chat_variables
WHERE session_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP(6))
ORDER BY name ASC`, sessionID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return nil, fmt.Errorf("query chat variables: %w", err)
	}
	defer rows.Close()
	var variables []model.ChatVariable
	for rows.Next() {
		var variable model.ChatVariable
		var raw []byte
		if err := rows.Scan(
			&variable.SessionID, &variable.OrganizationID, &variable.UserID,
			&variable.ConversationType, &variable.ConversationID,
			&variable.Name, &raw, &variable.ExpiresAt, &variable.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan chat variable: %w", err)
		}
		if err := json.Unmarshal(raw, &variable.Value); err != nil {
			return nil, fmt.Errorf("decode chat variable: %w", err)
		}
		variables = append(variables, variable)
	}
	return variables, rows.Err()
}

func (r *MySQLRepository) Upsert(ctx context.Context, variable model.ChatVariable) error {
	scope, err := requireVariableScope(ctx, variable.SessionID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(variable.Value)
	if err != nil {
		return fmt.Errorf("encode chat variable: %w", err)
	}
	expiresAt := time.Now().UTC().Add(variableTTL)
	if _, err := r.db.ExecContext(ctx, chatVariableUpsertSQL,
		scope.OrganizationID, scope.UserID, scope.ConversationType,
		scope.ConversationID, variable.SessionID, variable.Name, raw, expiresAt,
	); err != nil {
		return fmt.Errorf("upsert chat variable: %w", err)
	}
	return nil
}

func (r *MySQLRepository) Replace(
	ctx context.Context,
	sessionID string,
	variables []model.ChatVariable,
) error {
	scope, err := requireVariableScope(ctx, sessionID)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin chat variable transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
DELETE FROM chat_variables
WHERE organization_id = ? AND user_id = ? AND session_id = ?`,
		scope.OrganizationID, scope.UserID, sessionID,
	); err != nil {
		return fmt.Errorf("clear chat variables: %w", err)
	}
	expiresAt := time.Now().UTC().Add(variableTTL)
	for _, variable := range variables {
		raw, err := json.Marshal(variable.Value)
		if err != nil {
			return fmt.Errorf("encode chat variable: %w", err)
		}
		if _, err := tx.ExecContext(ctx, chatVariableUpsertSQL,
			scope.OrganizationID, scope.UserID, scope.ConversationType,
			scope.ConversationID, sessionID, variable.Name, raw, expiresAt,
		); err != nil {
			return fmt.Errorf("upsert chat variable: %w", err)
		}
	}
	return tx.Commit()
}

const chatVariableUpsertSQL = `
INSERT INTO chat_variables (
    organization_id, user_id, conversation_type, conversation_id,
    session_id, name, value, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
    conversation_type = VALUES(conversation_type),
    conversation_id = VALUES(conversation_id),
    value = VALUES(value),
    expires_at = VALUES(expires_at),
    updated_at = CURRENT_TIMESTAMP(6)`

func requireVariableScope(ctx context.Context, sessionID string) (tenancy.RunScope, error) {
	scope, err := tenancy.RequireRunScope(ctx)
	if err != nil {
		return tenancy.RunScope{}, err
	}
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(sessionID) != scope.SessionID {
		return tenancy.RunScope{}, tenancy.ErrNotFound
	}
	return scope, nil
}
