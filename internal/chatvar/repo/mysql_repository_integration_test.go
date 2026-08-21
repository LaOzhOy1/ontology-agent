//go:build integration

package repo

import (
	"context"
	"os"
	"testing"
	"time"

	"ontofly/internal/chatvar/model"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestMySQLChatVariablesAreTenantScopedAndReplaceIsComplete(t *testing.T) {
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
	sessionID := "00000000-0000-4000-8000-000000000601"
	scopeA := tenancy.RunScope{
		OrganizationID: "runtime-org", UserID: "runtime-user-a",
		ConversationType: tenancy.ConversationTypeChat, ConversationID: "chat-a",
		SessionID: sessionID, RunID: "00000000-0000-4000-8000-000000000611", AgentUID: "agent-a",
	}
	scopeB := tenancy.RunScope{
		OrganizationID: "runtime-org", UserID: "runtime-user-b",
		ConversationType: tenancy.ConversationTypeChat, ConversationID: "chat-b",
		SessionID: sessionID, RunID: "00000000-0000-4000-8000-000000000612", AgentUID: "agent-b",
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, "DELETE FROM chat_variables WHERE session_id = ?", sessionID)
	}()

	ctxA := tenancy.ContextWithRunScope(ctx, scopeA)
	ctxB := tenancy.ContextWithRunScope(ctx, scopeB)
	if err := repository.Replace(ctxA, sessionID, []model.ChatVariable{
		{Name: "symbol", Value: "AAPL"},
		{Name: "obsolete", Value: true},
	}); err != nil {
		t.Fatalf("replace user-a variables: %v", err)
	}
	if err := repository.Upsert(ctxB, model.ChatVariable{
		SessionID: sessionID, Name: "symbol", Value: "MSFT",
	}); err != nil {
		t.Fatalf("upsert user-b variable: %v", err)
	}
	if err := repository.Replace(ctxA, sessionID, []model.ChatVariable{
		{Name: "symbol", Value: "TSLA"},
	}); err != nil {
		t.Fatalf("replace user-a variables again: %v", err)
	}
	variablesA, err := repository.List(ctxA, sessionID)
	if err != nil || len(variablesA) != 1 || variablesA[0].Name != "symbol" || variablesA[0].Value != "TSLA" {
		t.Fatalf("user-a variables = %+v, error = %v", variablesA, err)
	}
	variablesB, err := repository.List(ctxB, sessionID)
	if err != nil || len(variablesB) != 1 || variablesB[0].Value != "MSFT" {
		t.Fatalf("user-b variables = %+v, error = %v", variablesB, err)
	}
}
