//go:build integration

package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	agentmodel "ontofly/internal/agentdsl/model"
	"ontofly/internal/builder/model"
	chatmodel "ontofly/internal/chat/model"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
	dbmysql "ontofly/pkg/mysql"
)

func TestBuilderThreadTenantIsolationAndTargetACL(t *testing.T) {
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

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	scopeA := tenancy.AccessScope{
		UserID: "builder-user-a-" + suffix, OrganizationID: "builder-org-" + suffix, Role: tenancy.RoleUser,
	}
	scopeB := tenancy.AccessScope{
		UserID: "builder-user-b-" + suffix, OrganizationID: scopeA.OrganizationID, Role: tenancy.RoleUser,
	}
	agentUID := seedBuilderTarget(t, ctx, db, scopeA, "builder-target-"+suffix)
	var threadIDs []string
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		for _, threadID := range threadIDs {
			_, _ = db.ExecContext(cleanup, "DELETE FROM builder_threads WHERE thread_id = ?", threadID)
		}
		_, _ = db.ExecContext(cleanup, "DELETE FROM ontofly_agent_definitions WHERE agent_uid = ?", agentUID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM ontofly_agents WHERE agent_uid = ?", agentUID)
	}()

	thread, err := repository.Create(ctx, scopeA, agentUID, "integration")
	if err != nil {
		t.Fatalf("create targeted Thread: %v", err)
	}
	threadIDs = append(threadIDs, thread.ThreadID)
	if thread.TargetAgentUID != agentUID || thread.ID == 0 {
		t.Fatalf("Thread = %+v", thread)
	}
	if _, err := repository.Create(ctx, scopeB, agentUID, "hidden target"); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-user target error = %v", err)
	}
	if _, err := repository.Get(ctx, scopeB, thread.ThreadID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-user Get error = %v", err)
	}
	if err := repository.Archive(ctx, scopeB, thread.ThreadID); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-user Archive error = %v", err)
	}

	var turnUID string
	if err := db.QueryRowContext(ctx, "SELECT UUID()").Scan(&turnUID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO builder_turns (
    turn_uid, thread_id, role, status, content, metadata
) VALUES (?, ?, 'user', 'completed', 'build an agent', JSON_OBJECT('source', 'integration'))`,
		turnUID, thread.ThreadID); err != nil {
		t.Fatal(err)
	}
	turns, err := repository.ListTurns(ctx, scopeA, thread.ThreadID, nil, 20)
	if err != nil || len(turns) != 1 || turns[0].Content != "build an agent" {
		t.Fatalf("Turns = %+v, error = %v", turns, err)
	}
	if _, err := repository.ListTurns(ctx, scopeB, thread.ThreadID, nil, 20); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-user ListTurns error = %v", err)
	}
	threads, err := repository.List(ctx, scopeA, model.ThreadStatusActive, nil, 20)
	if err != nil || len(threads) == 0 {
		t.Fatalf("Thread list = %+v, error = %v", threads, err)
	}
	if err := repository.Archive(ctx, scopeA, thread.ThreadID); err != nil {
		t.Fatalf("archive Thread: %v", err)
	}
	archived, err := repository.Get(ctx, scopeA, thread.ThreadID)
	if err != nil || archived.Status != model.ThreadStatusArchived {
		t.Fatalf("archived Thread = %+v, error = %v", archived, err)
	}
}

func TestBuilderRunStateMachineAndFencing(t *testing.T) {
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

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	scopeA := tenancy.AccessScope{
		UserID:         "builder-run-user-a-" + suffix,
		OrganizationID: "builder-run-org-" + suffix,
		Role:           tenancy.RoleUser,
	}
	scopeB := tenancy.AccessScope{
		UserID:         "builder-run-user-b-" + suffix,
		OrganizationID: scopeA.OrganizationID,
		Role:           tenancy.RoleUser,
	}
	thread, err := repository.Create(ctx, scopeA, "", "run state integration")
	if err != nil {
		t.Fatalf("create Builder Thread: %v", err)
	}
	defer func() {
		cleanup, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = db.ExecContext(cleanup, `
DELETE FROM run_snapshots
WHERE run_id IN (
    SELECT run_id FROM conversation_runs
    WHERE conversation_type = 'builder' AND conversation_id = ?
)`, thread.ThreadID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM builder_turns WHERE thread_id = ?", thread.ThreadID)
		_, _ = db.ExecContext(cleanup, `
DELETE FROM conversation_runs
WHERE conversation_type = 'builder' AND conversation_id = ?`, thread.ThreadID)
		_, _ = db.ExecContext(cleanup, "DELETE FROM builder_threads WHERE thread_id = ?", thread.ThreadID)
	}()
	limits := quota.DefaultLimits()
	limits.ActiveBuilderThreads = 1
	limits.MessageBytes = 1
	limitedRepository := NewMySQLRepository(db).WithLimits(limits)
	if _, err := limitedRepository.Create(ctx, scopeA, "", "over quota"); !errors.Is(err, quota.ErrTooManyRequests) {
		t.Fatalf("active Builder Thread quota error = %v", err)
	}
	if _, err := limitedRepository.PrepareTurn(
		ctx, scopeA, thread.ThreadID, "too large", "quota-turn",
	); !errors.Is(err, quota.ErrPayloadTooLarge) {
		t.Fatalf("Builder message byte quota error = %v", err)
	}
	var quotaRuns, quotaTurns int
	if err := db.QueryRowContext(ctx, `
SELECT
	(SELECT COUNT(*) FROM conversation_runs WHERE conversation_type = 'builder' AND conversation_id = ?),
	(SELECT COUNT(*) FROM builder_turns WHERE thread_id = ?)`,
		thread.ThreadID, thread.ThreadID,
	).Scan(&quotaRuns, &quotaTurns); err != nil {
		t.Fatal(err)
	}
	if quotaRuns != 0 || quotaTurns != 0 {
		t.Fatalf("quota rejection left runs/turns = %d/%d", quotaRuns, quotaTurns)
	}

	first, err := repository.PrepareTurn(ctx, scopeA, thread.ThreadID, "build it", "request-1")
	if err != nil {
		t.Fatalf("prepare first Turn: %v", err)
	}
	if first.Run.AgentUID == "" || first.Run.DefinitionRecordID == 0 {
		t.Fatalf("Builder definition was not pinned: %+v", first.Run)
	}
	for range 2 {
		retry, err := repository.PrepareTurn(ctx, scopeA, thread.ThreadID, "build it", "request-1")
		if err != nil || !retry.Idempotent || retry.Run.RunID != first.Run.RunID {
			t.Fatalf("idempotent retry = %+v, error = %v", retry, err)
		}
	}
	if _, err := repository.PrepareTurn(
		ctx, scopeA, thread.ThreadID, "parallel", "request-2",
	); !errors.Is(err, ErrActiveRun) {
		t.Fatalf("parallel Turn error = %v, want active Run", err)
	}
	if _, err := repository.PrepareTurn(
		ctx, scopeB, thread.ThreadID, "hidden", "request-hidden",
	); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-user PrepareTurn error = %v", err)
	}

	leaseOwner := "builder-integration-worker"
	leaseExpiry := time.Now().UTC().Add(time.Minute)
	if err := repository.MarkRunRunning(
		ctx, scopeA, thread.ThreadID, first.Run.RunID, leaseOwner, leaseExpiry,
	); err != nil {
		t.Fatalf("mark first Run running: %v", err)
	}
	if err := repository.MarkRunWaitingHuman(
		ctx, scopeA, thread.ThreadID, first.Run.RunID, leaseOwner, "approve?",
		[]byte(`{"waiting_human":{"prompt":"approve?"}}`),
	); err != nil {
		t.Fatalf("mark first Run waiting: %v", err)
	}
	if _, err := repository.PrepareResume(
		ctx, scopeB, thread.ThreadID, first.Run.RunID, leaseOwner, leaseExpiry,
	); !errors.Is(err, tenancy.ErrNotFound) {
		t.Fatalf("cross-user Resume error = %v", err)
	}
	resumed, err := repository.PrepareResume(
		ctx, scopeA, thread.ThreadID, first.Run.RunID, leaseOwner, leaseExpiry,
	)
	if err != nil || resumed.Run.Status != chatmodel.RunStatusRunning {
		t.Fatalf("prepare Resume = %+v, error = %v", resumed, err)
	}
	if _, err := repository.PrepareResume(
		ctx, scopeA, thread.ThreadID, first.Run.RunID, leaseOwner, leaseExpiry,
	); !errors.Is(err, tenancy.ErrConflict) {
		t.Fatalf("duplicate Resume error = %v", err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, thread.ThreadID, first.Run.RunID, leaseOwner,
		chatmodel.RunResult{
			Status:   chatmodel.RunStatusCompleted,
			Content:  "approved",
			Metadata: []byte(`{"think":"integration"}`),
		},
	); err != nil {
		t.Fatalf("complete resumed Run: %v", err)
	}

	second, err := repository.PrepareTurn(ctx, scopeA, thread.ThreadID, "second", "request-2")
	if err != nil {
		t.Fatalf("prepare second Turn: %v", err)
	}
	if err := repository.MarkRunRunning(
		ctx, scopeA, thread.ThreadID, second.Run.RunID, leaseOwner, leaseExpiry,
	); err != nil {
		t.Fatalf("mark second Run running: %v", err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, thread.ThreadID, second.Run.RunID, leaseOwner,
		chatmodel.RunResult{Status: chatmodel.RunStatusCompleted, Content: "second answer"},
	); err != nil {
		t.Fatalf("complete second Run: %v", err)
	}
	page, err := repository.ListTurns(ctx, scopeA, thread.ThreadID, nil, 3)
	if err != nil {
		t.Fatalf("list latest Turns: %v", err)
	}
	if len(page) != 3 || page[0].Content != "second answer" {
		t.Fatalf("latest Turn page = %+v", page)
	}
	older, err := repository.ListTurns(ctx, scopeA, thread.ThreadID, &model.TurnCursor{
		CreatedAt: page[len(page)-1].CreatedAt,
		ID:        page[len(page)-1].ID,
	}, 3)
	if err != nil || len(older) != 1 || older[0].Content != "build it" {
		t.Fatalf("older Turn page = %+v, error = %v", older, err)
	}

	var runs, turns int
	if err := db.QueryRowContext(ctx, `
SELECT
    (SELECT COUNT(*) FROM conversation_runs
     WHERE conversation_type = 'builder' AND conversation_id = ?),
    (SELECT COUNT(*) FROM builder_turns WHERE thread_id = ?)`,
		thread.ThreadID, thread.ThreadID).Scan(&runs, &turns); err != nil {
		t.Fatal(err)
	}
	if runs != 2 || turns != 4 {
		t.Fatalf("runs=%d turns=%d, want 2/4", runs, turns)
	}

	stale, err := repository.PrepareTurn(ctx, scopeA, thread.ThreadID, "stale", "request-stale")
	if err != nil {
		t.Fatalf("prepare stale Run: %v", err)
	}
	if err := repository.MarkRunRunning(
		ctx, scopeA, thread.ThreadID, stale.Run.RunID,
		"expired-builder-worker", time.Now().UTC().Add(-time.Minute),
	); err != nil {
		t.Fatalf("mark stale Run running: %v", err)
	}
	recovered, err := repository.RecoverStaleRuns(ctx, time.Now().UTC().Add(-5*time.Minute))
	if err != nil || recovered < 1 {
		t.Fatalf("recover stale Runs count=%d error=%v", recovered, err)
	}
	if err := repository.CompleteRun(
		ctx, scopeA, thread.ThreadID, stale.Run.RunID, "expired-builder-worker",
		chatmodel.RunResult{Status: chatmodel.RunStatusCompleted, Content: "late answer"},
	); !errors.Is(err, tenancy.ErrConflict) {
		t.Fatalf("expired worker completion error = %v", err)
	}
	var runStatus, turnStatus, errorCode string
	if err := db.QueryRowContext(ctx, `
SELECT runs.status, turns.status, runs.error_code
FROM conversation_runs AS runs
JOIN builder_turns AS turns
  ON turns.run_id = runs.run_id
 AND turns.role = 'assistant'
WHERE runs.run_id = ?`, stale.Run.RunID).Scan(&runStatus, &turnStatus, &errorCode); err != nil {
		t.Fatal(err)
	}
	if runStatus != chatmodel.RunStatusInterrupted ||
		turnStatus != chatmodel.RunStatusInterrupted ||
		errorCode != "stale_run_recovered" {
		t.Fatalf("stale states = %q/%q code=%q", runStatus, turnStatus, errorCode)
	}
}

func seedBuilderTarget(
	t *testing.T,
	ctx context.Context,
	db interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	},
	scope tenancy.AccessScope,
	agentKey string,
) string {
	t.Helper()
	var uid string
	if err := db.QueryRowContext(ctx, "SELECT UUID()").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	definition := agentmodel.AgentDefinition{
		ID: agentKey,
		Nodes: []agentmodel.Node{
			{ID: "trigger", Type: agentmodel.NodeTypeTrigger},
			{ID: "end", Type: agentmodel.NodeTypeEnd},
		},
		Edges: []agentmodel.Edge{{From: "trigger", To: "end"}},
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO ontofly_agents (
    agent_uid, agent_key, scope_key, owner_type, owner_id,
    organization_id, status, created_by
) VALUES (?, ?, ?, 'user', ?, ?, 'active', ?)`,
		uid, agentKey, scope.UserID, scope.UserID, scope.OrganizationID, scope.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (
    agent_uid, agent_id, state, dsl_content
) VALUES (?, ?, 'draft', ?)`, uid, agentKey, raw); err != nil {
		t.Fatal(err)
	}
	return uid
}
