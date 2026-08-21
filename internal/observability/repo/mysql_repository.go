package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
)

type MySQLRepository struct {
	db *sql.DB
}

func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

func (r *MySQLRepository) RecordEvent(ctx context.Context, event model.Event) error {
	if event.OrganizationID == "" || event.UserID == "" || event.RunID == "" {
		return tenancy.ErrUnauthenticated
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode trace event: %w", err)
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO trace_events (
    event_id, run_id, organization_id, user_id, conversation_type,
    conversation_id, agent_uid, node_id, status, event_json, created_at
) VALUES (UUID(), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.RunID, event.OrganizationID, event.UserID, event.ConversationType,
		event.ConversationID, event.AgentUID, event.NodeID, event.Status, raw, event.Timestamp)
	if err != nil {
		return fmt.Errorf("insert trace event: %w", err)
	}
	return nil
}

func (r *MySQLRepository) ListTrace(ctx context.Context, runID, organizationID string) ([]model.Event, error) {
	scope, err := tenancy.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	query := `
SELECT event_json
FROM trace_events
WHERE run_id = ?`
	args := []any{runID}
	query, args, err = appendTraceScope(query, args, scope, organizationID)
	if err != nil {
		return nil, err
	}
	query += " ORDER BY created_at ASC, id ASC"
	return r.queryEvents(ctx, query, args...)
}

func (r *MySQLRepository) ListEvents(ctx context.Context, organizationID string) ([]model.Event, error) {
	scope, err := tenancy.RequireUser(ctx)
	if err != nil {
		return nil, err
	}
	query := "SELECT event_json FROM trace_events WHERE 1 = 1"
	args := []any{}
	query, args, err = appendTraceScope(query, args, scope, organizationID)
	if err != nil {
		return nil, err
	}
	query += " ORDER BY created_at ASC, id ASC"
	return r.queryEvents(ctx, query, args...)
}

func (r *MySQLRepository) queryEvents(ctx context.Context, query string, args ...any) ([]model.Event, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query trace events: %w", err)
	}
	defer rows.Close()
	var events []model.Event
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan trace event: %w", err)
		}
		var event model.Event
		if err := json.Unmarshal(raw, &event); err != nil {
			return nil, fmt.Errorf("decode trace event: %w", err)
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func appendTraceScope(
	query string,
	args []any,
	scope tenancy.AccessScope,
	organizationID string,
) (string, []any, error) {
	switch scope.Role {
	case tenancy.RoleUser:
		query += " AND organization_id = ? AND user_id = ?"
		args = append(args, scope.OrganizationID, scope.UserID)
	case tenancy.RoleAdmin:
		query += " AND organization_id = ?"
		args = append(args, scope.OrganizationID)
	case tenancy.RolePlatformAdmin:
		if organizationID == "" {
			return "", nil, tenancy.ErrForbidden
		}
		query += " AND organization_id = ?"
		args = append(args, organizationID)
	default:
		return "", nil, tenancy.ErrForbidden
	}
	return query, args, nil
}
