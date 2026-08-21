//go:build integration

package runtimecleanup

import (
	"context"
	"os"
	"testing"
	"time"

	dbmysql "ontofly/pkg/mysql"
)

func TestMySQLCleanupIsBoundedAndPreservesChatHistory(t *testing.T) {
	dsn := os.Getenv("ONTOAGENT_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ONTOAGENT_MYSQL_DSN is not configured")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	db, err := dbmysql.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var agentUID string
	var definitionID uint64
	if err := db.QueryRowContext(ctx, `
SELECT resources.agent_uid, definitions.id
FROM ontofly_agents AS resources
JOIN ontofly_agent_definitions AS definitions
  ON definitions.agent_uid = resources.agent_uid
WHERE resources.agent_key = 'default-data-query-agent'
  AND resources.owner_type = 'system'
  AND definitions.state = 'published'
ORDER BY definitions.id DESC
LIMIT 1`).Scan(&agentUID, &definitionID); err != nil {
		t.Fatal(err)
	}
	var chatID, runID, messageID, eventSessionID string
	if err := db.QueryRowContext(ctx, "SELECT UUID(), UUID(), UUID(), UUID()").Scan(
		&chatID, &runID, &messageID, &eventSessionID,
	); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, "DELETE FROM run_snapshots WHERE run_id = ?", runID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM chat_messages WHERE chat_id = ?", chatID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM conversation_runs WHERE run_id = ?", runID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM chats WHERE chat_id = ?", chatID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM session_messages WHERE session_id = ?", eventSessionID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM chat_variables WHERE session_id = ?", eventSessionID)
	}()

	if _, err := db.ExecContext(ctx, `
INSERT INTO chats (chat_id, organization_id, user_id, agent_uid, title)
VALUES (?, 'cleanup-org', 'cleanup-user', ?, 'cleanup integration')`, chatID, agentUID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO conversation_runs (
	run_id, conversation_type, conversation_id, organization_id, user_id,
	agent_uid, status, client_request_id, definition_record_id, session_id
) VALUES (?, 'chat', ?, 'cleanup-org', 'cleanup-user', ?, 'waiting_human', 'cleanup-request', ?, ?)`,
		runID, chatID, agentUID, definitionID, eventSessionID,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
	INSERT INTO chat_messages (
		message_uid, chat_id, run_id, role, status, content
	) VALUES (?, ?, ?, 'assistant', 'streaming', 'durable conversation body')`,
		messageID, chatID, runID,
	); err != nil {
		t.Fatal(err)
	}
	expiredAt := time.Now().UTC().Add(-time.Hour)
	if _, err := db.ExecContext(ctx, `
INSERT INTO run_snapshots (
	run_id, organization_id, user_id, snapshot_json, expires_at
) VALUES (?, 'cleanup-org', 'cleanup-user', '{}', ?)`, runID, expiredAt); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO session_messages (
	session_id, organization_id, user_id, conversation_type, conversation_id,
	run_id, agent_uid, role, content, tool_calls, expires_at
) VALUES (?, 'cleanup-org', 'cleanup-user', 'chat', ?, ?, ?, 'user', 'runtime memory', '', ?)`,
		eventSessionID, chatID, runID, agentUID, expiredAt,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO chat_variables (
	organization_id, user_id, conversation_type, conversation_id,
	session_id, name, value, expires_at
) VALUES ('cleanup-org', 'cleanup-user', 'chat', ?, ?, 'state', '{}', ?)`,
		chatID, eventSessionID, expiredAt,
	); err != nil {
		t.Fatal(err)
	}

	cleaner := NewMySQLCleaner(db)
	dryRun, err := cleaner.Cleanup(ctx, Options{
		DryRun: true, BatchSize: 10, MaxBatches: 1, Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("dry-run cleanup: %v", err)
	}
	for _, table := range dryRun.Tables {
		if table.Candidates < 1 || table.Deleted != 0 {
			t.Fatalf("dry-run table result = %+v", table)
		}
	}
	applied, err := cleaner.Cleanup(ctx, Options{
		DryRun: false, BatchSize: 10, MaxBatches: 1, Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("applied cleanup: %v", err)
	}
	for _, table := range applied.Tables {
		if table.Deleted < 1 {
			t.Fatalf("applied table result = %+v", table)
		}
	}
	var messages int
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM chat_messages WHERE message_uid = ? AND content = 'durable conversation body'`,
		messageID,
	).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if messages != 1 {
		t.Fatalf("durable Chat messages after cleanup = %d, want 1", messages)
	}
}
