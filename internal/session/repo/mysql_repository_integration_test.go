//go:build integration

package repo

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"ontofly/internal/session/model"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestMySQLSessionMessagesAreTenantScoped(t *testing.T) {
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

	repository := NewMySQLRepository(db)
	sessionID := "00000000-0000-4000-8000-000000000501"
	scopeA := tenancy.RunScope{
		OrganizationID: "runtime-org", UserID: "runtime-user-a",
		ConversationType: tenancy.ConversationTypeChat, ConversationID: "chat-a",
		SessionID: sessionID, RunID: "00000000-0000-4000-8000-000000000511", AgentUID: "agent-a",
	}
	scopeB := tenancy.RunScope{
		OrganizationID: "runtime-org", UserID: "runtime-user-b",
		ConversationType: tenancy.ConversationTypeChat, ConversationID: "chat-b",
		SessionID: sessionID, RunID: "00000000-0000-4000-8000-000000000512", AgentUID: "agent-b",
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, "DELETE FROM session_messages WHERE session_id = ?", sessionID)
	}()

	ctxA := tenancy.ContextWithRunScope(ctx, scopeA)
	ctxB := tenancy.ContextWithRunScope(ctx, scopeB)
	if _, err := repository.AppendMessage(ctxA, model.Message{
		SessionID: sessionID, Role: model.RoleUser, Content: "private-a",
	}); err != nil {
		t.Fatalf("append user-a message: %v", err)
	}
	if _, err := repository.AppendMessage(ctxB, model.Message{
		SessionID: sessionID, Role: model.RoleUser, Content: "private-b",
	}); err != nil {
		t.Fatalf("append user-b message: %v", err)
	}
	messagesA, err := repository.ListMessages(ctxA, sessionID)
	if err != nil || len(messagesA) != 1 || messagesA[0].Content != "private-a" {
		t.Fatalf("user-a messages = %+v, error = %v", messagesA, err)
	}
	messagesB, err := repository.ListMessages(ctxB, sessionID)
	if err != nil || len(messagesB) != 1 || messagesB[0].Content != "private-b" {
		t.Fatalf("user-b messages = %+v, error = %v", messagesB, err)
	}
	if _, err := repository.ListMessages(ctxA, "00000000-0000-4000-8000-000000000599"); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("mismatched session error = %v, want ErrNotFound", err)
	}
}
