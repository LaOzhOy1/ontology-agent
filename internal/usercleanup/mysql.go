// Package usercleanup deletes one user's tenant-owned data with a dry-run
// report and an atomic apply path.
package usercleanup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
)

type TableResult struct {
	Table string `json:"table"`
	Rows  int64  `json:"rows"`
}

type Result struct {
	DryRun         bool          `json:"dry_run"`
	OrganizationID string        `json:"organization_id"`
	UserID         string        `json:"user_id"`
	Tables         []TableResult `json:"tables"`
}

type MySQLCleaner struct {
	db *sql.DB
}

func NewMySQLCleaner(db *sql.DB) *MySQLCleaner {
	return &MySQLCleaner{db: db}
}

func (c *MySQLCleaner) Cleanup(
	ctx context.Context,
	organizationID, userID string,
	apply bool,
) (Result, error) {
	organizationID = strings.TrimSpace(organizationID)
	userID = strings.TrimSpace(userID)
	if organizationID == "" || userID == "" {
		return Result{}, fmt.Errorf("organization and user are required")
	}
	result := Result{
		DryRun: !apply, OrganizationID: organizationID, UserID: userID,
		Tables: make([]TableResult, 0, len(userTables)+3),
	}
	if !apply {
		for _, table := range userTables {
			rows, err := countRows(ctx, c.db, table.query, organizationID, userID)
			if err != nil {
				return Result{}, fmt.Errorf("count %s: %w", table.name, err)
			}
			result.Tables = append(result.Tables, TableResult{Table: table.name, Rows: rows})
		}
		return result, nil
	}

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, fmt.Errorf("begin user cleanup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range deleteStatements {
		dbResult, err := tx.ExecContext(ctx, statement.query, organizationID, userID)
		if err != nil {
			return Result{}, fmt.Errorf("delete %s: %w", statement.name, err)
		}
		rows, err := dbResult.RowsAffected()
		if err != nil {
			return Result{}, fmt.Errorf("count deleted %s: %w", statement.name, err)
		}
		result.Tables = append(result.Tables, TableResult{Table: statement.name, Rows: rows})
	}
	anonymousActor := anonymizedActor(organizationID, userID)
	dbResult, err := tx.ExecContext(ctx, `
UPDATE audit_events
SET actor_user_id = ?
WHERE organization_id = ? AND actor_user_id = ?`,
		anonymousActor, organizationID, userID,
	)
	if err != nil {
		return Result{}, fmt.Errorf("anonymize audit events: %w", err)
	}
	rows, err := dbResult.RowsAffected()
	if err != nil {
		return Result{}, fmt.Errorf("count anonymized audit events: %w", err)
	}
	result.Tables = append(result.Tables, TableResult{Table: "audit_events_anonymized", Rows: rows})
	if err := tx.Commit(); err != nil {
		return Result{}, fmt.Errorf("commit user cleanup: %w", err)
	}
	return result, nil
}

type tableQuery struct {
	name  string
	query string
}

var userTables = []tableQuery{
	{name: "run_snapshots", query: `SELECT COUNT(*) FROM run_snapshots WHERE organization_id = ? AND user_id = ?`},
	{name: "session_messages", query: `SELECT COUNT(*) FROM session_messages WHERE organization_id = ? AND user_id = ?`},
	{name: "chat_variables", query: `SELECT COUNT(*) FROM chat_variables WHERE organization_id = ? AND user_id = ?`},
	{name: "trace_events", query: `SELECT COUNT(*) FROM trace_events WHERE organization_id = ? AND user_id = ?`},
	{name: "chat_messages", query: `SELECT COUNT(*) FROM chat_messages WHERE chat_id IN (SELECT chat_id FROM chats WHERE organization_id = ? AND user_id = ?)`},
	{name: "builder_turns", query: `SELECT COUNT(*) FROM builder_turns WHERE thread_id IN (SELECT thread_id FROM builder_threads WHERE organization_id = ? AND user_id = ?)`},
	{name: "conversation_runs", query: `SELECT COUNT(*) FROM conversation_runs WHERE organization_id = ? AND user_id = ?`},
	{name: "chats", query: `SELECT COUNT(*) FROM chats WHERE organization_id = ? AND user_id = ?`},
	{name: "builder_threads", query: `SELECT COUNT(*) FROM builder_threads WHERE organization_id = ? AND user_id = ?`},
	{name: "agent_definitions", query: `SELECT COUNT(*) FROM ontofly_agent_definitions WHERE agent_uid IN (SELECT agent_uid FROM ontofly_agents WHERE organization_id = ? AND owner_id = ? AND owner_type = 'user')`},
	{name: "agents", query: `SELECT COUNT(*) FROM ontofly_agents WHERE organization_id = ? AND owner_id = ? AND owner_type = 'user'`},
	{name: "audit_events_anonymized", query: `SELECT COUNT(*) FROM audit_events WHERE organization_id = ? AND actor_user_id = ?`},
}

var deleteStatements = []tableQuery{
	{name: "run_snapshots", query: `DELETE FROM run_snapshots WHERE organization_id = ? AND user_id = ?`},
	{name: "session_messages", query: `DELETE FROM session_messages WHERE organization_id = ? AND user_id = ?`},
	{name: "chat_variables", query: `DELETE FROM chat_variables WHERE organization_id = ? AND user_id = ?`},
	{name: "trace_events", query: `DELETE FROM trace_events WHERE organization_id = ? AND user_id = ?`},
	{name: "chat_messages", query: `DELETE FROM chat_messages WHERE chat_id IN (SELECT chat_id FROM chats WHERE organization_id = ? AND user_id = ?)`},
	{name: "builder_turns", query: `DELETE FROM builder_turns WHERE thread_id IN (SELECT thread_id FROM builder_threads WHERE organization_id = ? AND user_id = ?)`},
	{name: "run_snapshots_after_messages", query: `DELETE FROM run_snapshots WHERE organization_id = ? AND user_id = ?`},
	{name: "conversation_runs", query: `DELETE FROM conversation_runs WHERE organization_id = ? AND user_id = ?`},
	{name: "chats", query: `DELETE FROM chats WHERE organization_id = ? AND user_id = ?`},
	{name: "builder_threads", query: `DELETE FROM builder_threads WHERE organization_id = ? AND user_id = ?`},
	{name: "agent_definitions", query: `DELETE FROM ontofly_agent_definitions WHERE agent_uid IN (SELECT agent_uid FROM ontofly_agents WHERE organization_id = ? AND owner_id = ? AND owner_type = 'user')`},
	{name: "agents", query: `DELETE FROM ontofly_agents WHERE organization_id = ? AND owner_id = ? AND owner_type = 'user'`},
}

func countRows(
	ctx context.Context,
	queryer interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	},
	query, organizationID, userID string,
) (int64, error) {
	var rows int64
	err := queryer.QueryRowContext(ctx, query, organizationID, userID).Scan(&rows)
	return rows, err
}

func anonymizedActor(organizationID, userID string) string {
	sum := sha256.Sum256([]byte(organizationID + "\x00" + userID))
	return "deleted:" + hex.EncodeToString(sum[:16])
}
