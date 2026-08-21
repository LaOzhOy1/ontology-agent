//go:build integration

package repo

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"ontofly/internal/agentrun/model"
	"ontofly/internal/auth"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestSnapshotMySQLRepositoryTenantIsolation(t *testing.T) {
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
	var chatID, runID string
	if err := db.QueryRowContext(ctx, "SELECT UUID(), UUID()").Scan(&chatID, &runID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, "DELETE FROM run_snapshots WHERE run_id = ?", runID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM conversation_runs WHERE run_id = ?", runID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM chats WHERE chat_id = ?", chatID)
	}()
	if _, err := db.ExecContext(ctx, `
INSERT INTO chats (chat_id, organization_id, user_id, agent_uid, title)
VALUES (?, 'snapshot-org', 'snapshot-user-a', ?, 'snapshot integration')`, chatID, agentUID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO conversation_runs (
    run_id, conversation_type, conversation_id, organization_id, user_id,
    agent_uid, status, client_request_id, definition_record_id, session_id
) VALUES (?, 'chat', ?, 'snapshot-org', 'snapshot-user-a', ?, 'running', 'snapshot-request', ?, UUID())`,
		runID, chatID, agentUID, definitionID); err != nil {
		t.Fatal(err)
	}

	repository := NewSnapshotMySQLRepository(db)
	scopeA := auth.ContextWithUser(ctx, &auth.UserContext{
		UserID: "snapshot-user-a", OrganizationID: "snapshot-org", Role: tenancy.RoleUser,
	})
	scopeB := auth.ContextWithUser(ctx, &auth.UserContext{
		UserID: "snapshot-user-b", OrganizationID: "snapshot-org", Role: tenancy.RoleUser,
	})
	snapshot := model.RunSnapshot{
		RunID: runID, AgentID: agentUID, DefinitionRecordID: definitionID,
		DefinitionSource: model.DefinitionSourcePublished,
		State:            model.RunStateWaitingHuman, SuspendedNode: "approval",
		HumanPrompt: "approve?", CreatedAt: time.Now().UTC(),
	}
	if err := repository.Save(scopeA, snapshot); err != nil {
		t.Fatalf("save Snapshot: %v", err)
	}
	loaded, err := repository.Get(scopeA, runID)
	if err != nil || loaded.DefinitionRecordID != definitionID || loaded.HumanPrompt != "approve?" {
		t.Fatalf("loaded Snapshot = %+v, error = %v", loaded, err)
	}
	if _, err := repository.Get(scopeB, runID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant Get error = %v", err)
	}
	if err := repository.Delete(scopeB, runID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant Delete error = %v", err)
	}
	if err := repository.Delete(scopeA, runID); err != nil {
		t.Fatalf("delete Snapshot: %v", err)
	}
	if _, err := repository.Get(scopeA, runID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("Get after Delete error = %v", err)
	}
}
