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
	session_id TEXT NOT NULL,
	name TEXT NOT NULL,
	value JSONB NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	PRIMARY KEY (session_id, name)
);
`
	if _, err := r.db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("migrate chat variables: %w", err)
	}
	return nil
}

// List returns the current value of every variable for one session.
func (r *PostgresRepository) List(ctx context.Context, sessionID string) ([]model.ChatVariable, error) {
	const query = `
SELECT session_id, name, value, updated_at
FROM chat_variables
WHERE session_id = $1
ORDER BY name ASC
`
	rows, err := r.db.QueryContext(ctx, query, sessionID)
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
		if err := rows.Scan(&variable.SessionID, &variable.Name, &raw, &variable.UpdatedAt); err != nil {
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
	raw, err := json.Marshal(variable.Value)
	if err != nil {
		return fmt.Errorf("encode chat variable value: %w", err)
	}
	updatedAt := variable.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	const query = `
INSERT INTO chat_variables(session_id, name, value, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (session_id, name) DO UPDATE
SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at
`
	if _, err := r.db.ExecContext(ctx, query, variable.SessionID, variable.Name, raw, updatedAt); err != nil {
		return fmt.Errorf("upsert chat variable: %w", err)
	}
	return nil
}

// Replace overwrites the variable set for one session inside a transaction.
func (r *PostgresRepository) Replace(ctx context.Context, sessionID string, variables []model.ChatVariable) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin chat variable tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	const query = `
INSERT INTO chat_variables(session_id, name, value, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (session_id, name) DO UPDATE
SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at
`
	now := time.Now().UTC()
	for _, variable := range variables {
		raw, err := json.Marshal(variable.Value)
		if err != nil {
			return fmt.Errorf("encode chat variable value: %w", err)
		}
		if _, err := tx.ExecContext(ctx, query, sessionID, variable.Name, raw, now); err != nil {
			return fmt.Errorf("replace chat variable: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit chat variable tx: %w", err)
	}
	return nil
}
