// Package repo implements durable Chat persistence.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"ontofly/internal/chat/model"
	"ontofly/internal/metrics"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
)

var (
	ErrActiveRun        = errors.New("active run exists")
	ErrArchivedChat     = errors.New("chat is archived")
	ErrAgentUnavailable = errors.New("agent is unavailable")
)

// MySQLRepository persists Chats, messages, and conversation runs.
type MySQLRepository struct {
	db     *sql.DB
	limits quota.Limits
}

// NewMySQLRepository creates a Chat repository.
func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db, limits: quota.DefaultLimits()}
}

func (r *MySQLRepository) WithLimits(limits quota.Limits) *MySQLRepository {
	r.limits = limits
	return r
}

// Create creates a tenant-owned Chat after resolving a visible published Agent.
func (r *MySQLRepository) Create(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
	title string,
) (*model.Chat, error) {
	agentUID, err := r.resolvePublishedAgent(ctx, scope, agentRef)
	if err != nil {
		return nil, err
	}
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("open Chat quota connection: %w", err)
	}
	defer conn.Close()
	lockName, err := quota.AcquireMySQLLock(
		ctx, conn, "active-chat", scope.OrganizationID, scope.UserID,
	)
	if err != nil {
		return nil, err
	}
	defer quota.ReleaseMySQLLock(context.WithoutCancel(ctx), conn, lockName)
	var activeChats int64
	if err := conn.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM chats
WHERE organization_id = ? AND user_id = ? AND status = 'active'`,
		scope.OrganizationID, scope.UserID,
	).Scan(&activeChats); err != nil {
		return nil, fmt.Errorf("count active Chats: %w", err)
	}
	if activeChats >= int64(r.limits.ActiveChats) {
		return nil, quota.TooMany("active_chats", activeChats, r.limits.ActiveChats)
	}
	var chatID string
	if err := conn.QueryRowContext(ctx, "SELECT UUID()").Scan(&chatID); err != nil {
		return nil, fmt.Errorf("generate Chat ID: %w", err)
	}
	title = strings.TrimSpace(title)
	if len(title) > 256 {
		title = title[:256]
	}
	_, err = conn.ExecContext(ctx, `
INSERT INTO chats (
    chat_id, organization_id, user_id, agent_uid, title, status
) VALUES (?, ?, ?, ?, ?, 'active')`,
		chatID, scope.OrganizationID, scope.UserID, agentUID, title)
	if err != nil {
		return nil, fmt.Errorf("create Chat: %w", err)
	}
	return r.Get(ctx, scope, chatID)
}

// Get returns one Chat owned by the current user. Administrators intentionally
// use separate future query methods rather than widening this user path.
func (r *MySQLRepository) Get(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
) (*model.Chat, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT
    id, chat_id, organization_id, user_id, agent_uid, title, status,
    COALESCE(last_run_id, ''), last_message_at, created_at, updated_at,
    archived_at, lock_version
FROM chats
WHERE chat_id = ?
  AND organization_id = ?
  AND user_id = ?`, chatID, scope.OrganizationID, scope.UserID)
	chat, err := scanChat(row)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Chat: %w", err)
	}
	return chat, nil
}

// List returns a bounded keyset page ordered newest first.
func (r *MySQLRepository) List(
	ctx context.Context,
	scope tenancy.AccessScope,
	status string,
	cursor *model.ChatCursor,
	limit int,
) ([]model.Chat, error) {
	if limit <= 0 || limit > 101 {
		limit = 20
	}
	query := `
SELECT
    id, chat_id, organization_id, user_id, agent_uid, title, status,
    COALESCE(last_run_id, ''), last_message_at, created_at, updated_at,
    archived_at, lock_version
FROM chats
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
		return nil, fmt.Errorf("list Chats: %w", err)
	}
	defer rows.Close()
	var chats []model.Chat
	for rows.Next() {
		chat, err := scanChat(rows)
		if err != nil {
			return nil, fmt.Errorf("scan Chat list: %w", err)
		}
		chats = append(chats, *chat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Chats: %w", err)
	}
	return chats, nil
}

// ListMessages returns a newest-first keyset page for one owned Chat.
func (r *MySQLRepository) ListMessages(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	before *model.MessageCursor,
	limit int,
) ([]model.Message, error) {
	if limit <= 0 || limit > 101 {
		limit = 50
	}
	if _, err := r.Get(ctx, scope, chatID); err != nil {
		return nil, err
	}
	query := `
SELECT
    id, message_uid, chat_id, COALESCE(run_id, ''), role, status,
    content, metadata, error_code, error_message, created_at, updated_at
FROM chat_messages
WHERE chat_id = ?`
	args := []any{chatID}
	if before != nil {
		query += " AND (created_at < ? OR (created_at = ? AND id < ?))"
		args = append(args, before.CreatedAt, before.CreatedAt, before.ID)
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list Chat messages: %w", err)
	}
	defer rows.Close()
	var messages []model.Message
	for rows.Next() {
		message, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scan Chat message list: %w", err)
		}
		messages = append(messages, *message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Chat messages: %w", err)
	}
	return messages, nil
}

// Archive marks one owned Chat archived and rejects future messages.
func (r *MySQLRepository) Archive(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
) error {
	result, err := r.db.ExecContext(ctx, `
UPDATE chats
SET status = 'archived',
    archived_at = CURRENT_TIMESTAMP(6),
    lock_version = lock_version + 1
WHERE chat_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'active'`, chatID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return fmt.Errorf("archive Chat: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count archived Chats: %w", err)
	}
	if rows == 0 {
		return tenancy.ErrNotFound
	}
	return nil
}

// PrepareMessage atomically accepts one user message and creates its assistant
// placeholder plus queued Run.
func (r *MySQLRepository) PrepareMessage(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	content string,
	clientRequestID string,
) (*model.PreparedRun, error) {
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
		return nil, fmt.Errorf("open Chat Run quota connection: %w", err)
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
		return nil, fmt.Errorf("begin message transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	chat, err := lockChat(ctx, tx, scope, chatID)
	if err != nil {
		return nil, err
	}
	if chat.Status != model.ChatStatusActive {
		return nil, ErrArchivedChat
	}
	prepared, err := findPreparedRun(ctx, tx, scope, chatID, clientRequestID)
	if err == nil {
		prepared.Chat = *chat
		prepared.Idempotent = true
		metrics.IncIdempotencyHit()
		return prepared, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var messageCount int64
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM chat_messages WHERE chat_id = ?`, chatID).Scan(&messageCount); err != nil {
		return nil, fmt.Errorf("count Chat messages: %w", err)
	}
	if messageCount+2 > int64(r.limits.ConversationMessages) {
		return nil, quota.TooMany(
			"conversation_messages", messageCount, r.limits.ConversationMessages,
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
WHERE conversation_type = 'chat'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status IN ('queued', 'running', 'waiting_human')
LIMIT 1`, chatID, scope.OrganizationID, scope.UserID).Scan(&active)
	if err == nil {
		return nil, ErrActiveRun
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("check active Chat Run: %w", err)
	}

	var definitionRecordID uint64
	err = tx.QueryRowContext(ctx, `
SELECT id
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'published'
ORDER BY published_at DESC, id DESC
LIMIT 1`, chat.AgentUID).Scan(&definitionRecordID)
	if err == sql.ErrNoRows {
		return nil, ErrAgentUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("resolve published definition: %w", err)
	}

	var runID, sessionID, userMessageID, assistantMessageID string
	if err := tx.QueryRowContext(ctx, "SELECT UUID(), UUID(), UUID(), UUID()").Scan(
		&runID, &sessionID, &userMessageID, &assistantMessageID,
	); err != nil {
		return nil, fmt.Errorf("generate Chat run identifiers: %w", err)
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO conversation_runs (
    run_id, conversation_type, conversation_id, organization_id, user_id,
    agent_uid, status, client_request_id, definition_record_id, session_id
) VALUES (?, 'chat', ?, ?, ?, ?, 'queued', ?, ?, ?)`,
		runID, chatID, scope.OrganizationID, scope.UserID, chat.AgentUID,
		clientRequestID, definitionRecordID, sessionID); err != nil {
		return nil, fmt.Errorf("insert queued Chat Run: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO chat_messages (
    message_uid, chat_id, run_id, role, status, content
) VALUES
    (?, ?, ?, 'user', 'completed', ?),
    (?, ?, ?, 'assistant', 'streaming', '')`,
		userMessageID, chatID, runID, content,
		assistantMessageID, chatID, runID); err != nil {
		return nil, fmt.Errorf("insert Chat messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chats
SET last_run_id = ?,
    last_message_at = ?,
    lock_version = lock_version + 1
WHERE chat_id = ?`, runID, now, chatID); err != nil {
		return nil, fmt.Errorf("update Chat after message: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit message transaction: %w", err)
	}
	return &model.PreparedRun{
		Chat: *chat,
		Run: model.Run{
			RunID: runID, ConversationID: chatID,
			OrganizationID: scope.OrganizationID, UserID: scope.UserID,
			AgentUID: chat.AgentUID, Status: model.RunStatusQueued,
			ClientRequestID: clientRequestID, DefinitionRecordID: definitionRecordID,
			SessionID: sessionID, CreatedAt: now, UpdatedAt: now,
		},
		UserMessage: model.Message{
			MessageUID: userMessageID, ChatID: chatID, RunID: runID,
			Role: "user", Status: "completed", Content: content, CreatedAt: now, UpdatedAt: now,
		},
		AssistantMessage: model.Message{
			MessageUID: assistantMessageID, ChatID: chatID, RunID: runID,
			Role: "assistant", Status: "streaming", CreatedAt: now, UpdatedAt: now,
		},
	}, nil
}

// MarkRunRunning claims a queued Run for execution.
func (r *MySQLRepository) MarkRunRunning(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	runID string,
	leaseOwner string,
	leaseExpiresAt time.Time,
) error {
	leaseOwner = strings.TrimSpace(leaseOwner)
	if leaseOwner == "" {
		return fmt.Errorf("lease owner is required")
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE conversation_runs
SET status = 'running',
    started_at = COALESCE(started_at, CURRENT_TIMESTAMP(6)),
    lease_owner = ?,
    lease_expires_at = ?
WHERE run_id = ?
  AND conversation_type = 'chat'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'queued'`,
		leaseOwner, leaseExpiresAt, runID, chatID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return fmt.Errorf("mark Chat Run running: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count running Chat Runs: %w", err)
	}
	if rows != 1 {
		return tenancy.ErrConflict
	}
	return nil
}

// PrepareResume atomically claims one waiting-human Run for continuation.
func (r *MySQLRepository) PrepareResume(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	runID string,
	leaseOwner string,
	leaseExpiresAt time.Time,
) (*model.PreparedRun, error) {
	leaseOwner = strings.TrimSpace(leaseOwner)
	if leaseOwner == "" {
		return nil, fmt.Errorf("lease owner is required")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin Chat Resume: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	chat, err := lockChat(ctx, tx, scope, chatID)
	if err != nil {
		return nil, err
	}
	prepared, err := findPreparedRunByID(ctx, tx, scope, chatID, runID, true)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if prepared.Run.Status != model.RunStatusWaitingHuman {
		return nil, tenancy.ErrConflict
	}
	result, err := tx.ExecContext(ctx, `
UPDATE conversation_runs
SET status = 'running',
    lease_owner = ?,
    lease_expires_at = ?
WHERE run_id = ?
  AND conversation_type = 'chat'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'waiting_human'`,
		leaseOwner, leaseExpiresAt, runID, chatID, scope.OrganizationID, scope.UserID)
	if err != nil {
		return nil, fmt.Errorf("claim Chat Resume: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("count claimed Chat Resumes: %w", err)
	}
	if rows != 1 {
		return nil, tenancy.ErrConflict
	}
	prepared.Chat = *chat
	prepared.Run.Status = model.RunStatusRunning
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit Chat Resume: %w", err)
	}
	return prepared, nil
}

// RenewRunLease extends one active Run only for its current owner.
func (r *MySQLRepository) RenewRunLease(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	runID string,
	leaseOwner string,
	leaseExpiresAt time.Time,
) error {
	result, err := r.db.ExecContext(ctx, `
UPDATE conversation_runs
SET lease_expires_at = ?
WHERE run_id = ?
  AND conversation_type = 'chat'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'running'
  AND lease_owner = ?`,
		leaseExpiresAt, runID, chatID, scope.OrganizationID, scope.UserID, leaseOwner)
	if err != nil {
		return fmt.Errorf("renew Chat Run lease: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count renewed Chat Run leases: %w", err)
	}
	if rows != 1 {
		return tenancy.ErrConflict
	}
	return nil
}

// CompleteRun atomically commits one terminal Run and its assistant message.
func (r *MySQLRepository) CompleteRun(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	runID string,
	leaseOwner string,
	result model.RunResult,
) error {
	if len(result.Metadata) > r.limits.MetadataBytes {
		return quota.TooLarge(
			"metadata_bytes", int64(len(result.Metadata)), r.limits.MetadataBytes,
		)
	}
	if result.Status != model.RunStatusCompleted &&
		result.Status != model.RunStatusFailed &&
		result.Status != model.RunStatusInterrupted {
		return fmt.Errorf("unsupported terminal Run status %q", result.Status)
	}
	messageStatus := result.Status
	if result.Status == model.RunStatusCompleted {
		messageStatus = "completed"
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Run completion: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := lockChat(ctx, tx, scope, chatID); err != nil {
		return err
	}
	dbResult, err := tx.ExecContext(ctx, `
UPDATE conversation_runs
SET status = ?,
    completed_at = CURRENT_TIMESTAMP(6),
    lease_owner = '',
    lease_expires_at = NULL,
    error_code = ?,
    error_message = ?
WHERE run_id = ?
  AND conversation_type = 'chat'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status IN ('queued', 'running')
  AND (status = 'queued' OR lease_owner = ?)`,
		result.Status, result.ErrorCode, result.ErrorMessage, runID, chatID,
		scope.OrganizationID, scope.UserID, leaseOwner)
	if err != nil {
		return fmt.Errorf("complete Chat Run: %w", err)
	}
	rows, err := dbResult.RowsAffected()
	if err != nil {
		return fmt.Errorf("count completed Chat Runs: %w", err)
	}
	if rows != 1 {
		return tenancy.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chat_messages
SET status = ?,
    content = ?,
    metadata = ?,
    error_code = ?,
    error_message = ?
WHERE run_id = ?
  AND chat_id = ?
  AND role = 'assistant'`,
		messageStatus, result.Content, nullableJSON(result.Metadata),
		result.ErrorCode, result.ErrorMessage, runID, chatID); err != nil {
		return fmt.Errorf("complete assistant message: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chats
SET last_message_at = CURRENT_TIMESTAMP(6),
    lock_version = lock_version + 1
WHERE chat_id = ?`, chatID); err != nil {
		return fmt.Errorf("complete Chat: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Run completion: %w", err)
	}
	return nil
}

// MarkRunWaitingHuman persists a resumable intermediate state and assistant
// metadata while keeping the Run active.
func (r *MySQLRepository) MarkRunWaitingHuman(
	ctx context.Context,
	scope tenancy.AccessScope,
	chatID string,
	runID string,
	leaseOwner string,
	content string,
	metadata []byte,
) error {
	if len(metadata) > r.limits.MetadataBytes {
		return quota.TooLarge(
			"metadata_bytes", int64(len(metadata)), r.limits.MetadataBytes,
		)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin waiting-human transition: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := lockChat(ctx, tx, scope, chatID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
UPDATE conversation_runs
SET status = 'waiting_human',
    lease_owner = '',
    lease_expires_at = NULL
WHERE run_id = ?
  AND conversation_type = 'chat'
  AND conversation_id = ?
  AND organization_id = ?
  AND user_id = ?
  AND status = 'running'
  AND lease_owner = ?`,
		runID, chatID, scope.OrganizationID, scope.UserID, leaseOwner)
	if err != nil {
		return fmt.Errorf("mark Chat Run waiting for human: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count waiting Chat Runs: %w", err)
	}
	if rows != 1 {
		return tenancy.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE chat_messages
SET content = ?,
    metadata = ?
WHERE run_id = ?
  AND chat_id = ?
  AND role = 'assistant'`,
		content, nullableJSON(metadata), runID, chatID); err != nil {
		return fmt.Errorf("update waiting assistant message: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit waiting-human transition: %w", err)
	}
	return nil
}

// RecoverStaleRuns interrupts unclaimed queued Runs and expired running leases.
// waiting_human Runs are intentionally excluded.
func (r *MySQLRepository) RecoverStaleRuns(
	ctx context.Context,
	queuedBefore time.Time,
) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin stale Run recovery: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
UPDATE conversation_runs AS runs
JOIN chat_messages AS messages
  ON messages.run_id = runs.run_id
 AND messages.role = 'assistant'
SET runs.status = 'interrupted',
    runs.completed_at = CURRENT_TIMESTAMP(6),
    runs.lease_owner = '',
    runs.lease_expires_at = NULL,
    runs.error_code = 'stale_run_recovered',
    runs.error_message = 'run interrupted after worker lease expired',
    messages.status = 'interrupted',
    messages.error_code = 'stale_run_recovered',
    messages.error_message = 'run interrupted after worker lease expired'
WHERE runs.conversation_type = 'chat'
  AND (
      (runs.status = 'queued' AND runs.created_at < ?)
      OR
      (runs.status = 'running' AND runs.lease_expires_at < CURRENT_TIMESTAMP(6))
  )`, queuedBefore)
	if err != nil {
		return 0, fmt.Errorf("interrupt stale Runs: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count recovered stale Runs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE snapshots
FROM run_snapshots AS snapshots
JOIN conversation_runs AS runs
  ON runs.run_id = snapshots.run_id
WHERE runs.status = 'interrupted'
  AND runs.error_code = 'stale_run_recovered'`); err != nil {
		return 0, fmt.Errorf("delete stale Run snapshots: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit stale Run recovery: %w", err)
	}
	return count, nil
}

func (r *MySQLRepository) resolvePublishedAgent(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (string, error) {
	predicate, args, err := visibleAgentPredicate(scope)
	if err != nil {
		return "", err
	}
	query := `
SELECT resources.agent_uid
FROM ontofly_agents AS resources
WHERE (resources.agent_uid = ? OR resources.agent_key = ?)
  AND resources.status = 'active'
  AND (` + predicate + `)
  AND EXISTS (
      SELECT 1
      FROM ontofly_agent_definitions AS definitions
      WHERE definitions.agent_uid = resources.agent_uid
        AND definitions.state = 'published'
  )
ORDER BY CASE WHEN resources.agent_uid = ? THEN 0 ELSE 1 END
LIMIT 2`
	queryArgs := []any{agentRef, agentRef}
	queryArgs = append(queryArgs, args...)
	queryArgs = append(queryArgs, agentRef)
	rows, err := r.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return "", fmt.Errorf("resolve Chat Agent: %w", err)
	}
	defer rows.Close()
	var matches []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return "", fmt.Errorf("scan Chat Agent: %w", err)
		}
		matches = append(matches, uid)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("iterate Chat Agent matches: %w", err)
	}
	if len(matches) == 0 {
		return "", tenancy.ErrNotFound
	}
	if len(matches) > 1 && matches[0] != agentRef {
		return "", tenancy.ErrConflict
	}
	return matches[0], nil
}

func visibleAgentPredicate(scope tenancy.AccessScope) (string, []any, error) {
	switch scope.Role {
	case tenancy.RoleUser:
		return `(resources.owner_type = 'system' OR (
            resources.owner_type = 'user'
            AND resources.organization_id = ?
            AND resources.owner_id = ?
        ))`, []any{scope.OrganizationID, scope.UserID}, nil
	case tenancy.RoleAdmin:
		return `(resources.owner_type = 'system' OR (
            resources.owner_type = 'user'
            AND resources.organization_id = ?
        ))`, []any{scope.OrganizationID}, nil
	case tenancy.RolePlatformAdmin:
		return "1 = 1", nil, nil
	default:
		return "", nil, tenancy.ErrForbidden
	}
}

type scanner interface {
	Scan(...any) error
}

func scanChat(row scanner) (*model.Chat, error) {
	var chat model.Chat
	err := row.Scan(
		&chat.ID, &chat.ChatID, &chat.OrganizationID, &chat.UserID, &chat.AgentUID,
		&chat.Title, &chat.Status, &chat.LastRunID, &chat.LastMessageAt,
		&chat.CreatedAt, &chat.UpdatedAt, &chat.ArchivedAt, &chat.LockVersion,
	)
	return &chat, err
}

func lockChat(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	chatID string,
) (*model.Chat, error) {
	row := tx.QueryRowContext(ctx, `
SELECT
    id, chat_id, organization_id, user_id, agent_uid, title, status,
    COALESCE(last_run_id, ''), last_message_at, created_at, updated_at,
    archived_at, lock_version
FROM chats
WHERE chat_id = ?
  AND organization_id = ?
  AND user_id = ?
FOR UPDATE`, chatID, scope.OrganizationID, scope.UserID)
	chat, err := scanChat(row)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock Chat: %w", err)
	}
	return chat, nil
}

func scanMessage(row scanner) (*model.Message, error) {
	var message model.Message
	var metadata sql.RawBytes
	err := row.Scan(
		&message.ID, &message.MessageUID, &message.ChatID, &message.RunID,
		&message.Role, &message.Status, &message.Content, &metadata,
		&message.ErrorCode, &message.ErrorMessage,
		&message.CreatedAt, &message.UpdatedAt,
	)
	message.Metadata = append([]byte(nil), metadata...)
	return &message, err
}

func nullableJSON(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

func findPreparedRun(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	chatID string,
	clientRequestID string,
) (*model.PreparedRun, error) {
	var runID string
	err := tx.QueryRowContext(ctx, `
SELECT runs.run_id
FROM conversation_runs AS runs
WHERE runs.conversation_type = 'chat'
  AND runs.conversation_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?
  AND runs.client_request_id = ?`,
		chatID, scope.OrganizationID, scope.UserID, clientRequestID).Scan(&runID)
	if err != nil {
		return nil, err
	}
	return findPreparedRunByID(ctx, tx, scope, chatID, runID, false)
}

func findPreparedRunByID(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	chatID string,
	runID string,
	lock bool,
) (*model.PreparedRun, error) {
	var prepared model.PreparedRun
	query := `
SELECT
    runs.run_id, runs.conversation_id, runs.organization_id, runs.user_id,
    runs.agent_uid, runs.status, runs.client_request_id,
    runs.definition_record_id, runs.session_id,
    runs.started_at, runs.completed_at, runs.error_code, runs.error_message,
    runs.created_at, runs.updated_at
FROM conversation_runs AS runs
WHERE runs.conversation_type = 'chat'
  AND runs.conversation_id = ?
  AND runs.organization_id = ?
  AND runs.user_id = ?
  AND runs.run_id = ?`
	if lock {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, query,
		chatID, scope.OrganizationID, scope.UserID, runID).Scan(
		&prepared.Run.RunID, &prepared.Run.ConversationID,
		&prepared.Run.OrganizationID, &prepared.Run.UserID,
		&prepared.Run.AgentUID, &prepared.Run.Status,
		&prepared.Run.ClientRequestID, &prepared.Run.DefinitionRecordID,
		&prepared.Run.SessionID, &prepared.Run.StartedAt,
		&prepared.Run.CompletedAt, &prepared.Run.ErrorCode,
		&prepared.Run.ErrorMessage, &prepared.Run.CreatedAt,
		&prepared.Run.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
SELECT
    id, message_uid, chat_id, COALESCE(run_id, ''), role, status,
    content, metadata, error_code, error_message, created_at, updated_at
FROM chat_messages
WHERE run_id = ?
ORDER BY id`, prepared.Run.RunID)
	if err != nil {
		return nil, fmt.Errorf("load idempotent Chat messages: %w", err)
	}
	defer rows.Close()
	var messages []model.Message
	for rows.Next() {
		var message model.Message
		var metadata sql.RawBytes
		if err := rows.Scan(
			&message.ID, &message.MessageUID, &message.ChatID, &message.RunID,
			&message.Role, &message.Status, &message.Content, &metadata,
			&message.ErrorCode, &message.ErrorMessage,
			&message.CreatedAt, &message.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan idempotent Chat message: %w", err)
		}
		message.Metadata = append([]byte(nil), metadata...)
		messages = append(messages, message)
	}
	if len(messages) != 2 {
		return nil, fmt.Errorf("idempotent Chat Run has %d messages", len(messages))
	}
	prepared.UserMessage = messages[0]
	prepared.AssistantMessage = messages[1]
	return &prepared, rows.Err()
}
