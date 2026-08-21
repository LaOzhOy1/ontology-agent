// Package repo implements administrative MySQL queries.
package repo

import (
	"context"
	"database/sql"
	"fmt"

	"ontofly/internal/admin/model"
	"ontofly/internal/tenancy"
)

type MySQLRepository struct {
	db *sql.DB
}

func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

func (r *MySQLRepository) ListAgents(
	ctx context.Context,
	organizationID string,
	beforeID uint64,
	limit int,
) ([]model.Agent, error) {
	query := `
SELECT id, agent_uid, agent_key, owner_id, organization_id, status, created_at, updated_at
FROM ontofly_agents
WHERE organization_id = ? AND owner_type = 'user'`
	args := []any{organizationID}
	if beforeID > 0 {
		query += " AND id < ?"
		args = append(args, beforeID)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list admin Agents: %w", err)
	}
	defer rows.Close()
	var agents []model.Agent
	for rows.Next() {
		var agent model.Agent
		if err := rows.Scan(
			&agent.ID, &agent.AgentUID, &agent.AgentKey, &agent.OwnerID,
			&agent.OrganizationID, &agent.Status, &agent.CreatedAt, &agent.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan admin Agent: %w", err)
		}
		agents = append(agents, agent)
	}
	return agents, rows.Err()
}

func (r *MySQLRepository) ListConversations(
	ctx context.Context,
	organizationID,
	conversationType string,
	beforeID uint64,
	limit int,
) ([]model.Conversation, error) {
	var query string
	switch conversationType {
	case tenancy.ConversationTypeChat:
		query = `
SELECT
	id, chat_id, 'chat', organization_id, user_id, agent_uid, status,
	COALESCE(last_run_id, ''), last_message_at, created_at, updated_at
FROM chats
WHERE organization_id = ?`
	case tenancy.ConversationTypeBuilder:
		query = `
SELECT
	id, thread_id, 'builder', organization_id, user_id,
	COALESCE(target_agent_uid, ''), status,
	COALESCE(last_run_id, ''), last_message_at, created_at, updated_at
FROM builder_threads
WHERE organization_id = ?`
	default:
		return nil, fmt.Errorf("unsupported conversation type %q", conversationType)
	}
	args := []any{organizationID}
	if beforeID > 0 {
		query += " AND id < ?"
		args = append(args, beforeID)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list admin %s conversations: %w", conversationType, err)
	}
	defer rows.Close()
	var conversations []model.Conversation
	for rows.Next() {
		var conversation model.Conversation
		if err := rows.Scan(
			&conversation.ID, &conversation.ConversationID, &conversation.ConversationType,
			&conversation.OrganizationID, &conversation.UserID, &conversation.AgentUID,
			&conversation.Status, &conversation.LastRunID, &conversation.LastMessageAt,
			&conversation.CreatedAt, &conversation.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan admin %s conversation: %w", conversationType, err)
		}
		conversations = append(conversations, conversation)
	}
	return conversations, rows.Err()
}

func (r *MySQLRepository) ListAuditEvents(
	ctx context.Context,
	query model.Query,
) ([]model.AuditEvent, error) {
	statement := `
SELECT
	id, event_id, organization_id, actor_user_id, actor_role, action,
	resource_type, resource_id, result, request_id, metadata, created_at
FROM audit_events
WHERE organization_id = ?`
	args := []any{query.OrganizationID}
	if query.Action != "" {
		statement += " AND action = ?"
		args = append(args, query.Action)
	}
	if query.ResourceType != "" {
		statement += " AND resource_type = ?"
		args = append(args, query.ResourceType)
	}
	if query.ResourceID != "" {
		statement += " AND resource_id = ?"
		args = append(args, query.ResourceID)
	}
	if query.BeforeID > 0 {
		statement += " AND id < ?"
		args = append(args, query.BeforeID)
	}
	statement += " ORDER BY id DESC LIMIT ?"
	args = append(args, query.Limit)
	rows, err := r.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()
	var events []model.AuditEvent
	for rows.Next() {
		var event model.AuditEvent
		var metadata []byte
		if err := rows.Scan(
			&event.ID, &event.EventID, &event.OrganizationID, &event.ActorUserID,
			&event.ActorRole, &event.Action, &event.ResourceType, &event.ResourceID,
			&event.Result, &event.RequestID, &metadata, &event.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		event.Metadata = metadata
		events = append(events, event)
	}
	return events, rows.Err()
}

func (r *MySQLRepository) RecordAccess(
	ctx context.Context,
	scope tenancy.AccessScope,
	action,
	resourceType,
	resourceID,
	requestID string,
) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO audit_events (
	event_id, organization_id, actor_user_id, actor_role, action,
	resource_type, resource_id, result, request_id
) VALUES (UUID(), ?, ?, ?, ?, ?, ?, 'success', ?)`,
		scope.OrganizationID, scope.UserID, scope.Role, action,
		resourceType, resourceID, requestID,
	)
	if err != nil {
		return fmt.Errorf("record admin access: %w", err)
	}
	return nil
}
