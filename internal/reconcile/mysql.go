// Package reconcile reports tenant persistence counts and ownership anomalies.
package reconcile

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Item struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type Report struct {
	GeneratedAt     time.Time        `json:"generated_at"`
	Counts          []Item           `json:"counts"`
	Anomalies       []Item           `json:"anomalies"`
	OrphanRunGroups []OrphanRunGroup `json:"orphan_run_groups,omitempty"`
	Healthy         bool             `json:"healthy"`
}

type OrphanRunGroup struct {
	OrganizationID   string `json:"organization_id"`
	UserID           string `json:"user_id"`
	ConversationType string `json:"conversation_type"`
	Status           string `json:"status"`
	Count            int64  `json:"count"`
}

type MySQLReporter struct {
	db *sql.DB
}

func NewMySQLReporter(db *sql.DB) *MySQLReporter {
	return &MySQLReporter{db: db}
}

func (r *MySQLReporter) Report(ctx context.Context) (Report, error) {
	report := Report{
		GeneratedAt: time.Now().UTC(),
		Counts:      make([]Item, 0, len(countQueries)),
		Anomalies:   make([]Item, 0, len(anomalyQueries)),
		Healthy:     true,
	}
	for _, item := range countQueries {
		count, err := queryCount(ctx, r.db, item.query)
		if err != nil {
			return Report{}, fmt.Errorf("count %s: %w", item.name, err)
		}
		report.Counts = append(report.Counts, Item{Name: item.name, Count: count})
	}
	for _, item := range anomalyQueries {
		count, err := queryCount(ctx, r.db, item.query)
		if err != nil {
			return Report{}, fmt.Errorf("check %s: %w", item.name, err)
		}
		report.Anomalies = append(report.Anomalies, Item{Name: item.name, Count: count})
		if count > 0 {
			report.Healthy = false
		}
	}
	groups, err := loadOrphanRunGroups(ctx, r.db)
	if err != nil {
		return Report{}, fmt.Errorf("group orphan Runs: %w", err)
	}
	report.OrphanRunGroups = groups
	return report, nil
}

type namedQuery struct {
	name  string
	query string
}

var countQueries = []namedQuery{
	{name: "agents", query: `SELECT COUNT(*) FROM ontofly_agents`},
	{name: "agent_definitions", query: `SELECT COUNT(*) FROM ontofly_agent_definitions`},
	{name: "chats", query: `SELECT COUNT(*) FROM chats`},
	{name: "chat_messages", query: `SELECT COUNT(*) FROM chat_messages`},
	{name: "builder_threads", query: `SELECT COUNT(*) FROM builder_threads`},
	{name: "builder_turns", query: `SELECT COUNT(*) FROM builder_turns`},
	{name: "conversation_runs", query: `SELECT COUNT(*) FROM conversation_runs`},
	{name: "run_snapshots", query: `SELECT COUNT(*) FROM run_snapshots`},
}

var anomalyQueries = []namedQuery{
	{
		name: "definitions_without_agent",
		query: `SELECT COUNT(*)
FROM ontofly_agent_definitions AS definitions
LEFT JOIN ontofly_agents AS agents ON agents.agent_uid = definitions.agent_uid
WHERE definitions.agent_uid IS NULL OR agents.agent_uid IS NULL`,
	},
	{
		name: "user_agents_with_invalid_owner",
		query: `SELECT COUNT(*) FROM ontofly_agents
WHERE owner_type = 'user' AND (organization_id = '' OR owner_id = '')`,
	},
	{
		name: "system_agents_with_tenant_owner",
		query: `SELECT COUNT(*) FROM ontofly_agents
WHERE owner_type = 'system' AND (organization_id <> '' OR owner_id <> '')`,
	},
	{
		name: "chats_with_cross_tenant_agent",
		query: `SELECT COUNT(*)
FROM chats
JOIN ontofly_agents ON ontofly_agents.agent_uid = chats.agent_uid
WHERE ontofly_agents.owner_type = 'user'
  AND (ontofly_agents.organization_id <> chats.organization_id
       OR ontofly_agents.owner_id <> chats.user_id)`,
	},
	{
		name: "builder_threads_with_cross_tenant_target",
		query: `SELECT COUNT(*)
FROM builder_threads
JOIN ontofly_agents ON ontofly_agents.agent_uid = builder_threads.target_agent_uid
WHERE ontofly_agents.owner_type = 'user'
  AND (ontofly_agents.organization_id <> builder_threads.organization_id
       OR ontofly_agents.owner_id <> builder_threads.user_id)`,
	},
	{
		name: "runs_without_conversation",
		query: `SELECT COUNT(*)
FROM conversation_runs AS runs
LEFT JOIN chats
  ON runs.conversation_type = 'chat' AND chats.chat_id = runs.conversation_id
LEFT JOIN builder_threads
  ON runs.conversation_type = 'builder' AND builder_threads.thread_id = runs.conversation_id
WHERE (runs.conversation_type = 'chat' AND chats.chat_id IS NULL)
   OR (runs.conversation_type = 'builder' AND builder_threads.thread_id IS NULL)`,
	},
	{
		name: "runs_with_cross_tenant_conversation",
		query: `SELECT COUNT(*)
FROM conversation_runs AS runs
LEFT JOIN chats
  ON runs.conversation_type = 'chat' AND chats.chat_id = runs.conversation_id
LEFT JOIN builder_threads
  ON runs.conversation_type = 'builder' AND builder_threads.thread_id = runs.conversation_id
WHERE (runs.conversation_type = 'chat'
       AND (runs.organization_id <> chats.organization_id OR runs.user_id <> chats.user_id))
   OR (runs.conversation_type = 'builder'
       AND (runs.organization_id <> builder_threads.organization_id OR runs.user_id <> builder_threads.user_id))`,
	},
}

func queryCount(ctx context.Context, db *sql.DB, query string) (int64, error) {
	var count int64
	err := db.QueryRowContext(ctx, query).Scan(&count)
	return count, err
}

func loadOrphanRunGroups(ctx context.Context, db *sql.DB) ([]OrphanRunGroup, error) {
	rows, err := db.QueryContext(ctx, `
SELECT
	runs.organization_id, runs.user_id, runs.conversation_type, runs.status, COUNT(*)
FROM conversation_runs AS runs
LEFT JOIN chats
  ON runs.conversation_type = 'chat' AND chats.chat_id = runs.conversation_id
LEFT JOIN builder_threads
  ON runs.conversation_type = 'builder' AND builder_threads.thread_id = runs.conversation_id
WHERE (runs.conversation_type = 'chat' AND chats.chat_id IS NULL)
   OR (runs.conversation_type = 'builder' AND builder_threads.thread_id IS NULL)
GROUP BY
	runs.organization_id, runs.user_id, runs.conversation_type, runs.status
ORDER BY runs.organization_id, runs.user_id, runs.conversation_type, runs.status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]OrphanRunGroup, 0)
	for rows.Next() {
		var group OrphanRunGroup
		if err := rows.Scan(
			&group.OrganizationID, &group.UserID, &group.ConversationType,
			&group.Status, &group.Count,
		); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}
