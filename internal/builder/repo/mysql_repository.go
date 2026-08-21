// Package repo persists tenant-scoped Builder Threads.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	buildermodel "ontofly/internal/builder/model"
	chatmodel "ontofly/internal/chat/model"
	"ontofly/internal/metrics"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
)

var (
	ErrArchivedThread = errors.New("Builder Thread is archived")
	ErrActiveRun      = errors.New("active Builder Run exists")
	ErrBuilderMissing = errors.New("system Builder Agent is unavailable")
)

type MySQLRepository struct {
	db     *sql.DB
	limits quota.Limits
}

func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db, limits: quota.DefaultLimits()}
}

func (r *MySQLRepository) WithLimits(limits quota.Limits) *MySQLRepository {
	r.limits = limits
	return r
}

func (r *MySQLRepository) Create(
	ctx context.Context,
	scope tenancy.AccessScope,
	targetAgentRef string,
	title string,
) (*buildermodel.Thread, error) {
	var targetAgentUID any
	if targetAgentRef = strings.TrimSpace(targetAgentRef); targetAgentRef != "" {
		uid, err := r.resolveEditableTarget(ctx, scope, targetAgentRef)
		if err != nil {
			return nil, err
		}
		targetAgentUID = uid
	}
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("open Builder quota connection: %w", err)
	}
	defer conn.Close()
	lockName, err := quota.AcquireMySQLLock(
		ctx, conn, "active-builder-thread", scope.OrganizationID, scope.UserID,
	)
	if err != nil {
		return nil, err
	}
	defer quota.ReleaseMySQLLock(context.WithoutCancel(ctx), conn, lockName)
	var activeThreads int64
	if err := conn.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM builder_threads
WHERE organization_id = ? AND user_id = ? AND status = 'active'`,
		scope.OrganizationID, scope.UserID,
	).Scan(&activeThreads); err != nil {
		return nil, fmt.Errorf("count active Builder Threads: %w", err)
	}
	if activeThreads >= int64(r.limits.ActiveBuilderThreads) {
		return nil, quota.TooMany(
			"active_builder_threads", activeThreads, r.limits.ActiveBuilderThreads,
		)
	}
	var threadID string
	if err := conn.QueryRowContext(ctx, "SELECT UUID()").Scan(&threadID); err != nil {
		return nil, fmt.Errorf("generate Builder Thread ID: %w", err)
	}
	title = strings.TrimSpace(title)
	if len(title) > 256 {
		title = title[:256]
	}
	_, err = conn.ExecContext(ctx, `
INSERT INTO builder_threads (
    thread_id, organization_id, user_id, target_agent_uid, title
) VALUES (?, ?, ?, ?, ?)`,
		threadID, scope.OrganizationID, scope.UserID, targetAgentUID, title)
	if err != nil {
		return nil, fmt.Errorf("create Builder Thread: %w", err)
	}
	return r.Get(ctx, scope, threadID)
}

func (r *MySQLRepository) Get(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID string,
) (*buildermodel.Thread, error) {
	thread, err := scanThread(r.db.QueryRowContext(ctx, `
SELECT
    id, thread_id, organization_id, user_id,
    COALESCE(target_agent_uid, ''), title, status,
    COALESCE(last_run_id, ''), last_message_at, created_at, updated_at,
    archived_at, lock_version
FROM builder_threads
WHERE thread_id = ?
  AND organization_id = ?
  AND user_id = ?`, threadID, scope.OrganizationID, scope.UserID))
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Builder Thread: %w", err)
	}
	return thread, nil
}

func (r *MySQLRepository) List(
	ctx context.Context,
	scope tenancy.AccessScope,
	status string,
	cursor *buildermodel.ThreadCursor,
	limit int,
) ([]buildermodel.Thread, error) {
	if limit <= 0 || limit > 101 {
		limit = 20
	}
	query := `
SELECT
    id, thread_id, organization_id, user_id,
    COALESCE(target_agent_uid, ''), title, status,
    COALESCE(last_run_id, ''), last_message_at, created_at, updated_at,
    archived_at, lock_version
FROM builder_threads
WHERE organization_id = ?
  AND user_id = ?`
	args := []any{scope.OrganizationID, scope.UserID}
	if status != "" {
		query += " AND status = ?"
		args = append(args, status)
	}
	if cursor != nil {
		query += " AND (updated_at < ? OR (updated_at = ? AND id < ?))"
		args = append(args, cursor.UpdatedAt, cursor.UpdatedAt, cursor.ID)
	}
	query += " ORDER BY updated_at DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list Builder Threads: %w", err)
	}
	defer rows.Close()
	var threads []buildermodel.Thread
	for rows.Next() {
		thread, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan Builder Thread list: %w", err)
		}
		threads = append(threads, *thread)
	}
	return threads, rows.Err()
}

func (r *MySQLRepository) ListTurns(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID string,
	before *buildermodel.TurnCursor,
	limit int,
) ([]buildermodel.Turn, error) {
	if limit <= 0 || limit > 101 {
		limit = 50
	}
	if _, err := r.Get(ctx, scope, threadID); err != nil {
		return nil, err
	}
	query := `
SELECT
    id, turn_uid, thread_id, COALESCE(run_id, ''), role, status,
    content, metadata, error_code, error_message, created_at, updated_at
FROM builder_turns
WHERE thread_id = ?`
	args := []any{threadID}
	if before != nil {
		query += " AND (created_at < ? OR (created_at = ? AND id < ?))"
		args = append(args, before.CreatedAt, before.CreatedAt, before.ID)
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list Builder Turns: %w", err)
	}
	defer rows.Close()
	var turns []buildermodel.Turn
	for rows.Next() {
		turn, err := scanTurn(rows)
		if err != nil {
			return nil, fmt.Errorf("scan Builder Turn list: %w", err)
		}
		turns = append(turns, *turn)
	}
	return turns, rows.Err()
}

func (r *MySQLRepository) Archive(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID string,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Builder Thread archive: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
UPDATE builder_threads
SET status = 'archived',
    archived_at = CURRENT_TIMESTAMP(6),
    lock_version = lock_version + 1
WHERE thread_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'active'`, threadID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return fmt.Errorf("archive Builder Thread: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count archived Builder Threads: %w", err)
	}
	if rows != 1 {
		return tenancy.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE conversation_runs AS runs
JOIN builder_turns AS turns
  ON turns.run_id = runs.run_id
 AND turns.role = 'assistant'
SET runs.status = 'interrupted',
    runs.completed_at = CURRENT_TIMESTAMP(6),
    runs.lease_owner = '',
    runs.lease_expires_at = NULL,
    runs.error_code = 'thread_archived',
    runs.error_message = 'Builder Thread was archived',
    turns.status = 'interrupted',
    turns.error_code = 'thread_archived',
    turns.error_message = 'Builder Thread was archived'
WHERE runs.conversation_type = 'builder'
  AND runs.conversation_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?
  AND runs.status IN ('queued', 'running', 'waiting_human')`,
		threadID, scope.OrganizationID, scope.UserID); err != nil {
		return fmt.Errorf("interrupt archived Builder Runs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE snapshots
FROM run_snapshots AS snapshots
JOIN conversation_runs AS runs
  ON runs.run_id = snapshots.run_id
WHERE runs.conversation_type = 'builder'
  AND runs.conversation_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?`,
		threadID, scope.OrganizationID, scope.UserID); err != nil {
		return fmt.Errorf("delete archived Builder snapshots: %w", err)
	}
	return tx.Commit()
}

func (r *MySQLRepository) PrepareTurn(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID string,
	content string,
	clientRequestID string,
) (*buildermodel.PreparedRun, error) {
	content = strings.TrimSpace(content)
	clientRequestID = strings.TrimSpace(clientRequestID)
	if content == "" || clientRequestID == "" {
		return nil, fmt.Errorf("content and client_request_id are required")
	}
	if len([]byte(content)) > r.limits.MessageBytes {
		return nil, quota.TooLarge(
			"message_bytes", int64(len([]byte(content))), r.limits.MessageBytes,
		)
	}
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("open Builder Run quota connection: %w", err)
	}
	defer conn.Close()
	lockName, err := quota.AcquireMySQLLock(
		ctx, conn, "daily-run", scope.OrganizationID, scope.UserID,
	)
	if err != nil {
		return nil, err
	}
	defer quota.ReleaseMySQLLock(context.WithoutCancel(ctx), conn, lockName)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin Builder Turn: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	thread, err := lockThread(ctx, tx, scope, threadID)
	if err != nil {
		return nil, err
	}
	if thread.Status != buildermodel.ThreadStatusActive {
		return nil, ErrArchivedThread
	}
	prepared, err := findPreparedRun(ctx, tx, scope, threadID, clientRequestID)
	if err == nil {
		prepared.Thread = *thread
		prepared.Idempotent = true
		metrics.IncIdempotencyHit()
		return prepared, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var turnCount int64
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM builder_turns WHERE thread_id = ?`, threadID).Scan(&turnCount); err != nil {
		return nil, fmt.Errorf("count Builder Turns: %w", err)
	}
	if turnCount+2 > int64(r.limits.ConversationMessages) {
		return nil, quota.TooMany(
			"conversation_messages", turnCount, r.limits.ConversationMessages,
		)
	}
	dailyStart := time.Now().UTC().Truncate(24 * time.Hour)
	var dailyRuns int64
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM conversation_runs
WHERE organization_id = ? AND user_id = ? AND created_at >= ?`,
		scope.OrganizationID, scope.UserID, dailyStart,
	).Scan(&dailyRuns); err != nil {
		return nil, fmt.Errorf("count daily Runs: %w", err)
	}
	if dailyRuns >= int64(r.limits.DailyRuns) {
		return nil, quota.TooMany("daily_runs", dailyRuns, r.limits.DailyRuns)
	}
	var active int
	err = tx.QueryRowContext(ctx, `
SELECT 1
FROM conversation_runs
WHERE conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status IN ('queued', 'running', 'waiting_human')
LIMIT 1`, threadID, scope.OrganizationID, scope.UserID).Scan(&active)
	if err == nil {
		return nil, ErrActiveRun
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("check active Builder Run: %w", err)
	}
	var builderUID string
	var definitionRecordID uint64
	err = tx.QueryRowContext(ctx, `
SELECT resources.agent_uid, definitions.id
FROM ontofly_agents AS resources
JOIN ontofly_agent_definitions AS definitions
  ON definitions.agent_uid = resources.agent_uid
WHERE resources.agent_key = 'agent-builder'
  AND resources.owner_type = 'system'
  AND resources.status = 'active'
  AND definitions.state = 'published'
ORDER BY definitions.published_at DESC, definitions.id DESC
LIMIT 1`).Scan(&builderUID, &definitionRecordID)
	if err == sql.ErrNoRows {
		return nil, ErrBuilderMissing
	}
	if err != nil {
		return nil, fmt.Errorf("resolve system Builder definition: %w", err)
	}
	var runID, sessionID, userTurnID, assistantTurnID string
	if err := tx.QueryRowContext(ctx, "SELECT UUID(), UUID(), UUID(), UUID()").Scan(
		&runID, &sessionID, &userTurnID, &assistantTurnID,
	); err != nil {
		return nil, fmt.Errorf("generate Builder identifiers: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO conversation_runs (
    run_id, conversation_type, conversation_id, organization_id, user_id,
    agent_uid, status, client_request_id, definition_record_id, session_id
) VALUES (?, 'builder', ?, ?, ?, ?, 'queued', ?, ?, ?)`,
		runID, threadID, scope.OrganizationID, scope.UserID, builderUID,
		clientRequestID, definitionRecordID, sessionID); err != nil {
		return nil, fmt.Errorf("insert queued Builder Run: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO builder_turns (
    turn_uid, thread_id, run_id, role, status, content
) VALUES
    (?, ?, ?, 'user', 'completed', ?),
    (?, ?, ?, 'assistant', 'streaming', '')`,
		userTurnID, threadID, runID, content,
		assistantTurnID, threadID, runID); err != nil {
		return nil, fmt.Errorf("insert Builder Turns: %w", err)
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
UPDATE builder_threads
SET last_run_id = ?,
    last_message_at = ?,
    lock_version = lock_version + 1
WHERE thread_id = ?`, runID, now, threadID); err != nil {
		return nil, fmt.Errorf("update Builder Thread: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit Builder Turn: %w", err)
	}
	return &buildermodel.PreparedRun{
		Thread: *thread,
		Run: chatmodel.Run{
			RunID: runID, ConversationID: threadID,
			OrganizationID: scope.OrganizationID, UserID: scope.UserID,
			AgentUID: builderUID, Status: chatmodel.RunStatusQueued,
			ClientRequestID: clientRequestID, DefinitionRecordID: definitionRecordID,
			SessionID: sessionID, CreatedAt: now, UpdatedAt: now,
		},
		UserTurn: buildermodel.Turn{
			TurnUID: userTurnID, ThreadID: threadID, RunID: runID,
			Role: "user", Status: "completed", Content: content, CreatedAt: now, UpdatedAt: now,
		},
		AssistantTurn: buildermodel.Turn{
			TurnUID: assistantTurnID, ThreadID: threadID, RunID: runID,
			Role: "assistant", Status: "streaming", CreatedAt: now, UpdatedAt: now,
		},
	}, nil
}

func (r *MySQLRepository) MarkRunRunning(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID, runID, leaseOwner string,
	leaseExpiresAt time.Time,
) error {
	return requireOne(r.db.ExecContext(ctx, `
UPDATE conversation_runs
SET status = 'running',
    started_at = COALESCE(started_at, CURRENT_TIMESTAMP(6)),
    lease_owner = ?,
    lease_expires_at = ?
WHERE run_id = ?
  AND conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'queued'`,
		leaseOwner, leaseExpiresAt, runID, threadID, scope.OrganizationID, scope.UserID))
}

func (r *MySQLRepository) RenewRunLease(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID, runID, leaseOwner string,
	leaseExpiresAt time.Time,
) error {
	return requireOne(r.db.ExecContext(ctx, `
UPDATE conversation_runs
SET lease_expires_at = ?
WHERE run_id = ?
  AND conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'running'
  AND lease_owner = ?`,
		leaseExpiresAt, runID, threadID, scope.OrganizationID, scope.UserID, leaseOwner))
}

func (r *MySQLRepository) MarkRunWaitingHuman(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID, runID, leaseOwner, content string,
	metadata []byte,
) error {
	if len(metadata) > r.limits.MetadataBytes {
		return quota.TooLarge(
			"metadata_bytes", int64(len(metadata)), r.limits.MetadataBytes,
		)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := lockThread(ctx, tx, scope, threadID); err != nil {
		return err
	}
	if err := requireOne(tx.ExecContext(ctx, `
UPDATE conversation_runs
SET status = 'waiting_human',
    lease_owner = '',
    lease_expires_at = NULL
WHERE run_id = ?
  AND conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'running'
  AND lease_owner = ?`,
		runID, threadID, scope.OrganizationID, scope.UserID, leaseOwner)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE builder_turns
SET content = ?, metadata = ?
WHERE run_id = ? AND thread_id = ? AND role = 'assistant'`,
		content, nullableJSON(metadata), runID, threadID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *MySQLRepository) CompleteRun(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID, runID, leaseOwner string,
	result chatmodel.RunResult,
) error {
	if len(result.Metadata) > r.limits.MetadataBytes {
		return quota.TooLarge(
			"metadata_bytes", int64(len(result.Metadata)), r.limits.MetadataBytes,
		)
	}
	if result.Status != chatmodel.RunStatusCompleted &&
		result.Status != chatmodel.RunStatusFailed &&
		result.Status != chatmodel.RunStatusInterrupted {
		return fmt.Errorf("unsupported Builder terminal status %q", result.Status)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := lockThread(ctx, tx, scope, threadID); err != nil {
		return err
	}
	if err := requireOne(tx.ExecContext(ctx, `
UPDATE conversation_runs
SET status = ?,
    completed_at = CURRENT_TIMESTAMP(6),
    lease_owner = '',
    lease_expires_at = NULL,
    error_code = ?,
    error_message = ?
WHERE run_id = ?
  AND conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status IN ('queued', 'running')
  AND (status = 'queued' OR lease_owner = ?)`,
		result.Status, result.ErrorCode, result.ErrorMessage, runID, threadID,
		scope.OrganizationID, scope.UserID, leaseOwner)); err != nil {
		return err
	}
	messageStatus := result.Status
	if result.Status == chatmodel.RunStatusCompleted {
		messageStatus = "completed"
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE builder_turns
SET status = ?, content = ?, metadata = ?,
    error_code = ?, error_message = ?
WHERE run_id = ? AND thread_id = ? AND role = 'assistant'`,
		messageStatus, result.Content, nullableJSON(result.Metadata),
		result.ErrorCode, result.ErrorMessage, runID, threadID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE builder_threads
SET last_message_at = CURRENT_TIMESTAMP(6),
    lock_version = lock_version + 1
WHERE thread_id = ?`, threadID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *MySQLRepository) PrepareResume(
	ctx context.Context,
	scope tenancy.AccessScope,
	threadID, runID, leaseOwner string,
	leaseExpiresAt time.Time,
) (*buildermodel.PreparedRun, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	thread, err := lockThread(ctx, tx, scope, threadID)
	if err != nil {
		return nil, err
	}
	if thread.Status != buildermodel.ThreadStatusActive {
		return nil, ErrArchivedThread
	}
	prepared, err := findPreparedRunByID(ctx, tx, scope, threadID, runID, true)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if prepared.Run.Status != chatmodel.RunStatusWaitingHuman {
		return nil, tenancy.ErrConflict
	}
	if err := requireOne(tx.ExecContext(ctx, `
UPDATE conversation_runs
SET status = 'running',
    lease_owner = ?,
    lease_expires_at = ?
WHERE run_id = ?
  AND conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'waiting_human'`,
		leaseOwner, leaseExpiresAt, runID, threadID,
		scope.OrganizationID, scope.UserID)); err != nil {
		return nil, err
	}
	prepared.Thread = *thread
	prepared.Run.Status = chatmodel.RunStatusRunning
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return prepared, nil
}

func (r *MySQLRepository) RecoverStaleRuns(
	ctx context.Context,
	queuedBefore time.Time,
) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
UPDATE conversation_runs AS runs
JOIN builder_turns AS turns
  ON turns.run_id = runs.run_id
 AND turns.role = 'assistant'
SET runs.status = 'interrupted',
    runs.completed_at = CURRENT_TIMESTAMP(6),
    runs.lease_owner = '',
    runs.lease_expires_at = NULL,
    runs.error_code = 'stale_run_recovered',
    runs.error_message = 'run interrupted after worker lease expired',
    turns.status = 'interrupted',
    turns.error_code = 'stale_run_recovered',
    turns.error_message = 'run interrupted after worker lease expired'
WHERE runs.conversation_type = 'builder'
  AND (
      (runs.status = 'queued' AND runs.created_at < ?)
      OR
      (runs.status = 'running' AND runs.lease_expires_at < CURRENT_TIMESTAMP(6))
  )`, queuedBefore)
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
DELETE snapshots
FROM run_snapshots AS snapshots
JOIN conversation_runs AS runs
  ON runs.run_id = snapshots.run_id
WHERE runs.conversation_type = 'builder'
  AND runs.status = 'interrupted'
  AND runs.error_code = 'stale_run_recovered'`); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *MySQLRepository) resolveEditableTarget(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (string, error) {
	var predicate string
	var args []any
	switch scope.Role {
	case tenancy.RoleUser:
		predicate = "owner_type = 'user' AND organization_id = ? AND owner_id = ?"
		args = []any{scope.OrganizationID, scope.UserID}
	case tenancy.RoleAdmin:
		predicate = "owner_type = 'user' AND organization_id = ?"
		args = []any{scope.OrganizationID}
	default:
		return "", tenancy.ErrForbidden
	}
	query := `
SELECT agent_uid
FROM ontofly_agents
WHERE (agent_uid = ? OR agent_key = ?)
  AND status = 'active'
  AND (` + predicate + `)
ORDER BY CASE WHEN agent_uid = ? THEN 0 ELSE 1 END
LIMIT 2`
	queryArgs := []any{agentRef, agentRef}
	queryArgs = append(queryArgs, args...)
	queryArgs = append(queryArgs, agentRef)
	rows, err := r.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return "", fmt.Errorf("resolve Builder target Agent: %w", err)
	}
	defer rows.Close()
	var matches []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return "", err
		}
		matches = append(matches, uid)
	}
	if len(matches) == 0 {
		return "", tenancy.ErrNotFound
	}
	if len(matches) > 1 && matches[0] != agentRef {
		return "", tenancy.ErrConflict
	}
	return matches[0], nil
}

type scanner interface {
	Scan(...any) error
}

func scanThread(row scanner) (*buildermodel.Thread, error) {
	var thread buildermodel.Thread
	err := row.Scan(
		&thread.ID, &thread.ThreadID, &thread.OrganizationID, &thread.UserID,
		&thread.TargetAgentUID, &thread.Title, &thread.Status, &thread.LastRunID,
		&thread.LastMessageAt, &thread.CreatedAt, &thread.UpdatedAt,
		&thread.ArchivedAt, &thread.LockVersion,
	)
	return &thread, err
}

func scanTurn(row scanner) (*buildermodel.Turn, error) {
	var turn buildermodel.Turn
	var metadata sql.RawBytes
	err := row.Scan(
		&turn.ID, &turn.TurnUID, &turn.ThreadID, &turn.RunID,
		&turn.Role, &turn.Status, &turn.Content, &metadata,
		&turn.ErrorCode, &turn.ErrorMessage, &turn.CreatedAt, &turn.UpdatedAt,
	)
	turn.Metadata = append([]byte(nil), metadata...)
	return &turn, err
}

func lockThread(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	threadID string,
) (*buildermodel.Thread, error) {
	thread, err := scanThread(tx.QueryRowContext(ctx, `
SELECT
    id, thread_id, organization_id, user_id,
    COALESCE(target_agent_uid, ''), title, status,
    COALESCE(last_run_id, ''), last_message_at, created_at, updated_at,
    archived_at, lock_version
FROM builder_threads
WHERE thread_id = ?
  AND organization_id = ?
  AND user_id = ?
FOR UPDATE`, threadID, scope.OrganizationID, scope.UserID))
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock Builder Thread: %w", err)
	}
	return thread, nil
}

func findPreparedRun(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	threadID, clientRequestID string,
) (*buildermodel.PreparedRun, error) {
	var runID string
	if err := tx.QueryRowContext(ctx, `
SELECT run_id
FROM conversation_runs
WHERE conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND client_request_id = ?`,
		threadID, scope.OrganizationID, scope.UserID, clientRequestID).Scan(&runID); err != nil {
		return nil, err
	}
	return findPreparedRunByID(ctx, tx, scope, threadID, runID, false)
}

func findPreparedRunByID(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	threadID, runID string,
	lock bool,
) (*buildermodel.PreparedRun, error) {
	query := `
SELECT
    run_id, conversation_id, organization_id, user_id, agent_uid,
    status, client_request_id, definition_record_id, session_id,
    started_at, completed_at, error_code, error_message, created_at, updated_at
FROM conversation_runs
WHERE conversation_type = 'builder'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND run_id = ?`
	if lock {
		query += " FOR UPDATE"
	}
	var prepared buildermodel.PreparedRun
	err := tx.QueryRowContext(ctx, query,
		threadID, scope.OrganizationID, scope.UserID, runID).Scan(
		&prepared.Run.RunID, &prepared.Run.ConversationID,
		&prepared.Run.OrganizationID, &prepared.Run.UserID,
		&prepared.Run.AgentUID, &prepared.Run.Status,
		&prepared.Run.ClientRequestID, &prepared.Run.DefinitionRecordID,
		&prepared.Run.SessionID, &prepared.Run.StartedAt, &prepared.Run.CompletedAt,
		&prepared.Run.ErrorCode, &prepared.Run.ErrorMessage,
		&prepared.Run.CreatedAt, &prepared.Run.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
SELECT
    id, turn_uid, thread_id, COALESCE(run_id, ''), role, status,
    content, metadata, error_code, error_message, created_at, updated_at
FROM builder_turns
WHERE run_id = ?
ORDER BY id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var turns []buildermodel.Turn
	for rows.Next() {
		turn, err := scanTurn(rows)
		if err != nil {
			return nil, err
		}
		turns = append(turns, *turn)
	}
	if len(turns) != 2 {
		return nil, fmt.Errorf("Builder Run has %d Turns", len(turns))
	}
	prepared.UserTurn = turns[0]
	prepared.AssistantTurn = turns[1]
	return &prepared, rows.Err()
}

func requireOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return tenancy.ErrConflict
	}
	return nil
}

func nullableJSON(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}
