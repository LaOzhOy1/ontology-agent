//go:build integration

package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"ontofly/internal/chat/model"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestChatActiveQuotaIsSerializedAcrossRepositoryInstances(t *testing.T) {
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
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	scope := tenancy.AccessScope{
		OrganizationID: "quota-org-" + suffix,
		UserID:         "quota-user-" + suffix,
		Role:           tenancy.RoleUser,
	}
	limits := quota.DefaultLimits()
	limits.ActiveChats = 1
	const workers = 8
	var wait sync.WaitGroup
	results := make(chan error, workers)
	for index := range workers {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			repository := NewMySQLRepository(db).WithLimits(limits)
			_, err := repository.Create(
				ctx, scope, "default-data-query-agent", fmt.Sprintf("quota-%d", index),
			)
			results <- err
		}(index)
	}
	wait.Wait()
	close(results)
	var succeeded, rejected int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, quota.ErrTooManyRequests):
			rejected++
		default:
			t.Fatalf("unexpected concurrent Create error: %v", err)
		}
	}
	if succeeded != 1 || rejected != workers-1 {
		t.Fatalf("concurrent quota results succeeded/rejected = %d/%d", succeeded, rejected)
	}
	if _, err := db.ExecContext(
		context.Background(),
		"DELETE FROM chats WHERE organization_id = ? AND user_id = ?",
		scope.OrganizationID, scope.UserID,
	); err != nil {
		t.Fatalf("cleanup quota Chats: %v", err)
	}
}

func TestChatMessageIdempotencyAndTenantIsolation(t *testing.T) {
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
	leaseOwner := "integration-worker"
	leaseExpiry := time.Now().UTC().Add(time.Minute)
	scopeA := tenancy.AccessScope{UserID: "chat-user-a", OrganizationID: "chat-org", Role: tenancy.RoleUser}
	scopeB := tenancy.AccessScope{UserID: "chat-user-b", OrganizationID: "chat-org", Role: tenancy.RoleUser}
	chat, err := repository.Create(ctx, scopeA, "default-data-query-agent", "integration")
	if err != nil {
		t.Fatalf("create Chat: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanupCtx, `
DELETE FROM run_snapshots
WHERE run_id IN (
	SELECT run_id FROM conversation_runs
	WHERE conversation_type = 'chat' AND conversation_id = ?
)`, chat.ChatID)
		_, _ = db.ExecContext(cleanupCtx, "DELETE FROM chat_messages WHERE chat_id = ?", chat.ChatID)
		_, _ = db.ExecContext(cleanupCtx, `
DELETE FROM conversation_runs
WHERE conversation_type = 'chat' AND conversation_id = ?`, chat.ChatID)
		_, _ = db.ExecContext(cleanupCtx, "DELETE FROM chats WHERE chat_id = ?", chat.ChatID)
	}()
	limits := quota.DefaultLimits()
	limits.ActiveChats = 1
	limits.MessageBytes = 1
	limitedRepository := NewMySQLRepository(db).WithLimits(limits)
	if _, err := limitedRepository.Create(
		ctx, scopeA, "default-data-query-agent", "over quota",
	); !errors.Is(err, quota.ErrTooManyRequests) {
		t.Fatalf("active Chat quota error = %v", err)
	}
	if _, err := limitedRepository.PrepareMessage(
		ctx, scopeA, chat.ChatID, "too large", "quota-message",
	); !errors.Is(err, quota.ErrPayloadTooLarge) {
		t.Fatalf("message byte quota error = %v", err)
	}
	var quotaRuns, quotaMessages int
	if err := db.QueryRowContext(ctx, `
SELECT
	(SELECT COUNT(*) FROM conversation_runs WHERE conversation_id = ?),
	(SELECT COUNT(*) FROM chat_messages WHERE chat_id = ?)`,
		chat.ChatID, chat.ChatID,
	).Scan(&quotaRuns, &quotaMessages); err != nil {
		t.Fatal(err)
	}
	if quotaRuns != 0 || quotaMessages != 0 {
		t.Fatalf("quota rejection left runs/messages = %d/%d", quotaRuns, quotaMessages)
	}
	if _, err := repository.Get(ctx, scopeB, chat.ChatID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant Get error = %v", err)
	}
	if _, err := repository.ListMessages(ctx, scopeB, chat.ChatID, nil, 20); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant ListMessages error = %v", err)
	}
	if err := repository.Archive(ctx, scopeB, chat.ChatID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant Archive error = %v", err)
	}
	if _, err := repository.PrepareMessage(ctx, scopeB, chat.ChatID, "hidden", "request-hidden"); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant PrepareMessage error = %v", err)
	}
	first, err := repository.PrepareMessage(ctx, scopeA, chat.ChatID, "hello", "request-1")
	if err != nil {
		t.Fatalf("prepare first message: %v", err)
	}
	for range 2 {
		retry, err := repository.PrepareMessage(ctx, scopeA, chat.ChatID, "hello", "request-1")
		if err != nil || !retry.Idempotent || retry.Run.RunID != first.Run.RunID {
			t.Fatalf("idempotent retry = %+v, error = %v", retry, err)
		}
	}
	if _, err := repository.PrepareMessage(ctx, scopeA, chat.ChatID, "second", "request-2"); !errors.Is(err, ErrActiveRun) {
		t.Fatalf("parallel message error = %v, want active Run", err)
	}
	if err := repository.MarkRunRunning(ctx, scopeA, chat.ChatID, first.Run.RunID, leaseOwner, leaseExpiry); err != nil {
		t.Fatalf("mark first Run running: %v", err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, chat.ChatID, first.Run.RunID, leaseOwner,
		model.RunResult{
			Status: model.RunStatusCompleted, Content: "answer",
			Metadata: []byte(`{"think":"integration"}`),
		},
	); err != nil {
		t.Fatalf("complete first Run: %v", err)
	}
	second, err := repository.PrepareMessage(ctx, scopeA, chat.ChatID, "second", "request-2")
	if err != nil || second.Idempotent {
		t.Fatalf("prepare second message = %+v, error = %v", second, err)
	}
	if err := repository.MarkRunRunning(ctx, scopeA, chat.ChatID, second.Run.RunID, leaseOwner, leaseExpiry); err != nil {
		t.Fatalf("mark second Run running: %v", err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, chat.ChatID, second.Run.RunID, leaseOwner,
		model.RunResult{Status: model.RunStatusCompleted, Content: "second answer"},
	); err != nil {
		t.Fatalf("complete second Run: %v", err)
	}
	page, err := repository.ListMessages(ctx, scopeA, chat.ChatID, nil, 3)
	if err != nil {
		t.Fatalf("list latest messages: %v", err)
	}
	if len(page) != 3 || page[0].Content != "second answer" {
		t.Fatalf("latest message page = %+v", page)
	}
	older, err := repository.ListMessages(ctx, scopeA, chat.ChatID, &model.MessageCursor{
		CreatedAt: page[len(page)-1].CreatedAt,
		ID:        page[len(page)-1].ID,
	}, 3)
	if err != nil || len(older) != 1 || older[0].Content != "hello" {
		t.Fatalf("older message page = %+v, error = %v", older, err)
	}
	third, err := repository.PrepareMessage(ctx, scopeA, chat.ChatID, "needs approval", "request-3")
	if err != nil {
		t.Fatalf("prepare HITL message: %v", err)
	}
	if err := repository.MarkRunRunning(ctx, scopeA, chat.ChatID, third.Run.RunID, leaseOwner, leaseExpiry); err != nil {
		t.Fatalf("mark HITL Run running: %v", err)
	}
	if err := repository.MarkRunWaitingHuman(
		ctx, scopeA, chat.ChatID, third.Run.RunID, leaseOwner, "", []byte(`{"waiting_human":{"prompt":"approve?"}}`),
	); err != nil {
		t.Fatalf("mark Run waiting: %v", err)
	}
	if _, err := repository.PrepareResume(ctx, scopeB, chat.ChatID, third.Run.RunID, leaseOwner, leaseExpiry); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-tenant Resume error = %v", err)
	}
	resumed, err := repository.PrepareResume(ctx, scopeA, chat.ChatID, third.Run.RunID, leaseOwner, leaseExpiry)
	if err != nil || resumed.Run.Status != model.RunStatusRunning {
		t.Fatalf("prepare Resume = %+v, error = %v", resumed, err)
	}
	if _, err := repository.PrepareResume(ctx, scopeA, chat.ChatID, third.Run.RunID, leaseOwner, leaseExpiry); !errors.Is(err, tenancy.ErrConflict) {
		t.Fatalf("duplicate Resume error = %v", err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, chat.ChatID, third.Run.RunID, leaseOwner,
		model.RunResult{Status: model.RunStatusCompleted, Content: "approved"},
	); err != nil {
		t.Fatalf("complete resumed Run: %v", err)
	}
	chats, err := repository.List(ctx, scopeA, model.ChatStatusActive, nil, 20)
	if err != nil || len(chats) == 0 || chats[0].ID == 0 {
		t.Fatalf("Chat list = %+v, error = %v", chats, err)
	}
	var runs, messages int
	if err := db.QueryRowContext(ctx, `
SELECT
    (SELECT COUNT(*) FROM conversation_runs WHERE conversation_id = ?),
    (SELECT COUNT(*) FROM chat_messages WHERE chat_id = ?)`,
		chat.ChatID, chat.ChatID).Scan(&runs, &messages); err != nil {
		t.Fatal(err)
	}
	if runs != 3 || messages != 6 {
		t.Fatalf("runs=%d messages=%d, want 3/6", runs, messages)
	}
	var metadata string
	if err := db.QueryRowContext(ctx, `
SELECT metadata
FROM chat_messages
WHERE message_uid = ?`, first.AssistantMessage.MessageUID).Scan(&metadata); err != nil {
		t.Fatal(err)
	}
	if metadata != `{"think": "integration"}` && metadata != `{"think":"integration"}` {
		t.Fatalf("assistant metadata = %q", metadata)
	}
	stale, err := repository.PrepareMessage(ctx, scopeA, chat.ChatID, "stale worker", "request-stale")
	if err != nil {
		t.Fatalf("prepare stale Run: %v", err)
	}
	if err := repository.MarkRunRunning(
		ctx, scopeA, chat.ChatID, stale.Run.RunID, "expired-worker", time.Now().UTC().Add(-time.Minute),
	); err != nil {
		t.Fatalf("mark stale Run running: %v", err)
	}
	recovered, err := repository.RecoverStaleRuns(ctx, time.Now().UTC().Add(-5*time.Minute))
	if err != nil || recovered < 1 {
		t.Fatalf("recover stale Runs count=%d error=%v", recovered, err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, chat.ChatID, stale.Run.RunID, "expired-worker",
		model.RunResult{Status: model.RunStatusCompleted, Content: "late answer"},
	); !errors.Is(err, tenancy.ErrConflict) {
		t.Fatalf("expired worker completion error = %v", err)
	}
	var staleRunStatus, staleMessageStatus, staleErrorCode string
	if err := db.QueryRowContext(ctx, `
SELECT runs.status, messages.status, runs.error_code
FROM conversation_runs AS runs
JOIN chat_messages AS messages
  ON messages.run_id = runs.run_id
 AND messages.role = 'assistant'
WHERE runs.run_id = ?`, stale.Run.RunID).Scan(
		&staleRunStatus, &staleMessageStatus, &staleErrorCode,
	); err != nil {
		t.Fatal(err)
	}
	if staleRunStatus != model.RunStatusInterrupted ||
		staleMessageStatus != model.RunStatusInterrupted ||
		staleErrorCode != "stale_run_recovered" {
		t.Fatalf("stale states = %q/%q code=%q", staleRunStatus, staleMessageStatus, staleErrorCode)
	}
}
