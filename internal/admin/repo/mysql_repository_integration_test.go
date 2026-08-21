//go:build integration

package repo

import (
	"context"
	"os"
	"testing"
	"time"

	"ontofly/internal/admin/model"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestMySQLAdministrativeQueriesStayWithinOrganization(t *testing.T) {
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

	var agentA, agentB, chatA, chatB, threadA, threadB string
	if err := db.QueryRowContext(ctx, "SELECT UUID(), UUID(), UUID(), UUID(), UUID(), UUID()").Scan(
		&agentA, &agentB, &chatA, &chatB, &threadA, &threadB,
	); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, "DELETE FROM chats WHERE chat_id IN (?, ?)", chatA, chatB)
		_, _ = db.ExecContext(cleanup, "DELETE FROM builder_threads WHERE thread_id IN (?, ?)", threadA, threadB)
		_, _ = db.ExecContext(cleanup, "DELETE FROM audit_events WHERE resource_id IN (?, ?, ?)", agentA, agentB, "admin-org-a")
		_, _ = db.ExecContext(cleanup, "DELETE FROM ontofly_agents WHERE agent_uid IN (?, ?)", agentA, agentB)
	}()
	for _, record := range []struct {
		uid, key, org, user string
	}{
		{uid: agentA, key: "admin-agent-a", org: "admin-org-a", user: "admin-user-a"},
		{uid: agentB, key: "admin-agent-b", org: "admin-org-b", user: "admin-user-b"},
	} {
		if _, err := db.ExecContext(ctx, `
INSERT INTO ontofly_agents (
	agent_uid, agent_key, scope_key, owner_type, owner_id,
	organization_id, status, created_by
) VALUES (?, ?, CONCAT('integration:', ?), 'user', ?, ?, 'active', ?)`,
			record.uid, record.key, record.uid, record.user, record.org, record.user,
		); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO chats (chat_id, organization_id, user_id, agent_uid, title)
VALUES (?, 'admin-org-a', 'admin-user-a', ?, 'secret title a'),
       (?, 'admin-org-b', 'admin-user-b', ?, 'secret title b')`,
		chatA, agentA, chatB, agentB,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO builder_threads (
	thread_id, organization_id, user_id, target_agent_uid, title
) VALUES (?, 'admin-org-a', 'admin-user-a', ?, 'builder a'),
         (?, 'admin-org-b', 'admin-user-b', ?, 'builder b')`,
		threadA, agentA, threadB, agentB,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO audit_events (
	event_id, organization_id, actor_user_id, actor_role, action,
	resource_type, resource_id, result
) VALUES
	(UUID(), 'admin-org-a', 'admin-user-a', 'user', 'agent.create', 'agent', ?, 'success'),
	(UUID(), 'admin-org-b', 'admin-user-b', 'user', 'agent.create', 'agent', ?, 'success')`,
		agentA, agentB,
	); err != nil {
		t.Fatal(err)
	}

	repository := NewMySQLRepository(db)
	agents, err := repository.ListAgents(ctx, "admin-org-a", 0, 10)
	if err != nil || len(agents) != 1 || agents[0].AgentUID != agentA {
		t.Fatalf("org-a Agents = %+v, error = %v", agents, err)
	}
	chats, err := repository.ListConversations(
		ctx, "admin-org-a", tenancy.ConversationTypeChat, 0, 10,
	)
	if err != nil || len(chats) != 1 || chats[0].ConversationID != chatA {
		t.Fatalf("org-a Chats = %+v, error = %v", chats, err)
	}
	threads, err := repository.ListConversations(
		ctx, "admin-org-a", tenancy.ConversationTypeBuilder, 0, 10,
	)
	if err != nil || len(threads) != 1 || threads[0].ConversationID != threadA {
		t.Fatalf("org-a Threads = %+v, error = %v", threads, err)
	}
	events, err := repository.ListAuditEvents(ctx, model.Query{
		OrganizationID: "admin-org-a", Action: "agent.create", Limit: 10,
	})
	if err != nil || len(events) != 1 || events[0].ResourceID != agentA {
		t.Fatalf("org-a audit events = %+v, error = %v", events, err)
	}
	scope := tenancy.AccessScope{
		UserID: "admin-reader", OrganizationID: "admin-org-a", Role: tenancy.RoleAdmin,
	}
	if err := repository.RecordAccess(
		ctx, scope, "admin.chat.list", "chat", "admin-org-a", "request-admin-a",
	); err != nil {
		t.Fatalf("record admin access: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM audit_events
WHERE organization_id = 'admin-org-a'
  AND actor_user_id = 'admin-reader'
  AND request_id = 'request-admin-a'
  AND resource_id = 'admin-org-a'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("admin access audit count = %d, want 1", count)
	}
}
