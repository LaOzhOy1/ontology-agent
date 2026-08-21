package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"

	"ontofly/internal/agentdsl/model"
	"ontofly/internal/httpapi"
	"ontofly/internal/tenancy"
)

// MySQLRepository persists draft, published, and archived Agent definitions in MySQL.
type MySQLRepository struct {
	db        *sql.DB
	seedPaths []string
}

type agentResource struct {
	UID            string
	Key            string
	OwnerType      string
	OwnerID        string
	OrganizationID string
}

// NewMySQLRepository creates a MySQL-backed Agent definition repository.
func NewMySQLRepository(db *sql.DB, seedPaths ...string) *MySQLRepository {
	return &MySQLRepository{db: db, seedPaths: seedPaths}
}

// Migrate adds configured seed Agents that are not already present.
func (r *MySQLRepository) Migrate(ctx context.Context) error {
	return r.seed(ctx)
}

// GetDefinition returns the published definition (runtime path).
func (r *MySQLRepository) GetDefinition(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	const query = `SELECT dsl_content FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'published' ORDER BY published_at DESC LIMIT 1`
	return r.scanDefinition(ctx, query, agentID)
}

// GetDraft returns the current draft definition.
func (r *MySQLRepository) GetDraft(ctx context.Context, agentID string) (*model.AgentDefinition, error) {
	const query = `SELECT dsl_content FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'draft' LIMIT 1`
	return r.scanDefinition(ctx, query, agentID)
}

// DraftExists checks if a draft record exists.
func (r *MySQLRepository) DraftExists(ctx context.Context, agentID string) (bool, error) {
	var exists int
	err := r.db.QueryRowContext(ctx, "SELECT 1 FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'draft' LIMIT 1", agentID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check draft exists: %w", err)
	}
	return true, nil
}

// UpdateDraft replaces the draft definition content.
func (r *MySQLRepository) UpdateDraft(ctx context.Context, agentID string, definition model.AgentDefinition) error {
	content, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("marshal definition: %w", err)
	}
	result, err := r.db.ExecContext(ctx,
		"UPDATE ontofly_agent_definitions SET dsl_content = ? WHERE agent_id = ? AND state = 'draft'",
		content, agentID)
	if err != nil {
		return fmt.Errorf("update draft: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		// No draft exists — insert one
		_, err = r.db.ExecContext(ctx,
			"INSERT INTO ontofly_agent_definitions (agent_id, state, dsl_content) VALUES (?, 'draft', ?)",
			agentID, content)
		if err != nil {
			return fmt.Errorf("insert draft: %w", err)
		}
	}
	return nil
}

// Publish archives the current published record and promotes the draft.
func (r *MySQLRepository) Publish(ctx context.Context, agentID string) (*model.DefinitionRecord, error) {
	now := time.Now().UTC()
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Archive current published
	_, err = tx.ExecContext(ctx,
		"UPDATE ontofly_agent_definitions SET state = 'archived', archived_at = ? WHERE agent_id = ? AND state = 'published'",
		now, agentID)
	if err != nil {
		return nil, fmt.Errorf("archive published: %w", err)
	}

	// Get draft content
	var content []byte
	err = tx.QueryRowContext(ctx,
		"SELECT dsl_content FROM ontofly_agent_definitions WHERE agent_id = ? AND state = 'draft'", agentID).Scan(&content)
	if err != nil {
		return nil, fmt.Errorf("read draft: %w", err)
	}

	// Insert new published record
	result, err := tx.ExecContext(ctx,
		"INSERT INTO ontofly_agent_definitions (agent_id, state, dsl_content, published_at) VALUES (?, 'published', ?, ?)",
		agentID, content, now)
	if err != nil {
		return nil, fmt.Errorf("insert published: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit publish: %w", err)
	}

	recordID, _ := result.LastInsertId()
	var definition model.AgentDefinition
	_ = json.Unmarshal(content, &definition)

	return &model.DefinitionRecord{
		RecordID:    fmt.Sprintf("pub_%d", recordID),
		AgentID:     agentID,
		State:       model.DefinitionStatePublished,
		DSLContent:  definition,
		PublishedAt: &now,
	}, nil
}

// ListVersions returns published and archived records for one agent.
func (r *MySQLRepository) ListVersions(ctx context.Context, agentID string) ([]model.DefinitionRecord, error) {
	const query = `SELECT id, agent_id, state, published_at, archived_at FROM ontofly_agent_definitions WHERE agent_id = ? AND state IN ('published', 'archived') ORDER BY published_at DESC`
	rows, err := r.db.QueryContext(ctx, query, agentID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	defer rows.Close()

	var records []model.DefinitionRecord
	for rows.Next() {
		var rec model.DefinitionRecord
		var id int64
		if err := rows.Scan(&id, &rec.AgentID, &rec.State, &rec.PublishedAt, &rec.ArchivedAt); err != nil {
			return nil, fmt.Errorf("scan version: %w", err)
		}
		rec.RecordID = fmt.Sprintf("rec_%d", id)
		records = append(records, rec)
	}
	return records, rows.Err()
}

// Rollback restores an archived record as the current draft.
func (r *MySQLRepository) Rollback(ctx context.Context, agentID string, recordID string) error {
	// Parse numeric ID from recordID
	var id int64
	if _, err := fmt.Sscanf(recordID, "rec_%d", &id); err != nil {
		return fmt.Errorf("invalid record_id format: %s", recordID)
	}

	var content []byte
	err := r.db.QueryRowContext(ctx,
		"SELECT dsl_content FROM ontofly_agent_definitions WHERE id = ? AND agent_id = ?", id, agentID).Scan(&content)
	if err != nil {
		return fmt.Errorf("read archived: %w", err)
	}

	_, err = r.db.ExecContext(ctx,
		"UPDATE ontofly_agent_definitions SET dsl_content = ? WHERE agent_id = ? AND state = 'draft'",
		content, agentID)
	if err != nil {
		return fmt.Errorf("update draft from rollback: %w", err)
	}
	return nil
}

// ListAgents returns summaries of all agents.
func (r *MySQLRepository) ListAgents(ctx context.Context) ([]model.AgentSummary, error) {
	const query = `
SELECT agent_id, state,
       JSON_LENGTH(dsl_content, '$.nodes') AS node_count,
       published_at
FROM ontofly_agent_definitions
WHERE state IN ('draft', 'published')
ORDER BY agent_id, state`

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer rows.Close()

	byID := map[string]*model.AgentSummary{}
	order := []string{}
	for rows.Next() {
		var agentID, state string
		var nodeCount sql.NullInt64
		var publishedAt *time.Time
		if err := rows.Scan(&agentID, &state, &nodeCount, &publishedAt); err != nil {
			return nil, fmt.Errorf("scan agent summary: %w", err)
		}
		summary, ok := byID[agentID]
		if !ok {
			summary = &model.AgentSummary{AgentID: agentID}
			byID[agentID] = summary
			order = append(order, agentID)
		}
		switch state {
		case "draft":
			summary.HasDraft = true
			summary.State = "draft"
			if nodeCount.Valid {
				summary.NodeCount = int(nodeCount.Int64)
			}
		case "published":
			summary.HasPublished = true
			summary.State = "published"
			summary.PublishedAt = publishedAt
			if nodeCount.Valid {
				summary.NodeCount = int(nodeCount.Int64)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agents: %w", err)
	}

	results := make([]model.AgentSummary, 0, len(order))
	for _, id := range order {
		results = append(results, *byID[id])
	}
	return results, nil
}

// GetDefinitionForScope returns a published Agent visible to the caller.
func (r *MySQLRepository) GetDefinitionForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (*model.AgentDefinition, error) {
	resource, err := r.resolveAgent(ctx, r.db, scope, agentRef, false, false)
	if err != nil {
		return nil, err
	}
	const query = `
SELECT dsl_content
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'published'
ORDER BY published_at DESC, id DESC
LIMIT 1`
	return r.scanDefinition(ctx, query, resource.UID)
}

// GetDefinitionRecordForScope returns the exact immutable published version
// pinned by a conversation Run. Archived published records remain runnable.
func (r *MySQLRepository) GetDefinitionRecordForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentUID string,
	recordID uint64,
) (*model.AgentDefinition, error) {
	predicate, args, err := accessPredicate(scope, false)
	if err != nil {
		return nil, err
	}
	query := `
SELECT definitions.dsl_content
FROM ontofly_agent_definitions AS definitions
JOIN ontofly_agents AS resources
  ON resources.agent_uid = definitions.agent_uid
WHERE definitions.id = ?
  AND definitions.agent_uid = ?
  AND definitions.state IN ('published', 'archived')
  AND (` + predicate + `)
LIMIT 1`
	queryArgs := []any{recordID, agentUID}
	queryArgs = append(queryArgs, args...)
	return r.scanDefinition(ctx, query, queryArgs...)
}

// GetDraftForScope returns an editable draft only when the caller can manage
// the owning resource.
func (r *MySQLRepository) GetDraftForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (*model.AgentDefinition, error) {
	resource, err := r.resolveAgent(ctx, r.db, scope, agentRef, true, false)
	if err != nil {
		return nil, err
	}
	const query = `
SELECT dsl_content
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1`
	return r.scanDefinition(ctx, query, resource.UID)
}

// GetSystemDraft resolves only a system-owned Agent, regardless of whether a
// user Agent has the same human-readable key.
func (r *MySQLRepository) GetSystemDraft(
	ctx context.Context,
	agentRef string,
) (*model.AgentDefinition, error) {
	resource, err := r.resolveSystemAgent(ctx, r.db, agentRef, false)
	if err != nil {
		return nil, err
	}
	const query = `
SELECT dsl_content
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1`
	return r.scanDefinition(ctx, query, resource.UID)
}

// UpdateSystemDraft updates only a system-owned Agent and requires a platform
// administrator at the repository boundary.
func (r *MySQLRepository) UpdateSystemDraft(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
	definition model.AgentDefinition,
) error {
	if scope.Role != tenancy.RolePlatformAdmin || scope.UserID == "" {
		return tenancy.ErrForbidden
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin system draft update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	resource, err := r.resolveSystemAgent(ctx, tx, agentRef, true)
	if err != nil {
		return err
	}
	definition.ID = resource.Key
	content, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("marshal system definition: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET dsl_content = ?
WHERE agent_uid = ?
  AND state = 'draft'`, content, resource.UID)
	if err != nil {
		return fmt.Errorf("update system draft: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated system drafts: %w", err)
	}
	if rows == 0 {
		var exists int
		err := tx.QueryRowContext(ctx, `
SELECT 1
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1`, resource.UID).Scan(&exists)
		if err == sql.ErrNoRows {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("check unchanged system draft: %w", err)
		}
	}
	if err := writeAuditEvent(ctx, tx, scope, "system_agent.update_draft", resource.UID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit system draft update: %w", err)
	}
	return nil
}

// PublishSystem serializes publication on a system resource row.
func (r *MySQLRepository) PublishSystem(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (*model.DefinitionRecord, error) {
	if scope.Role != tenancy.RolePlatformAdmin || scope.UserID == "" {
		return nil, tenancy.ErrForbidden
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin system publish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	resource, err := r.resolveSystemAgent(ctx, tx, agentRef, true)
	if err != nil {
		return nil, err
	}
	var content []byte
	err = tx.QueryRowContext(ctx, `
SELECT dsl_content
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1
FOR UPDATE`, resource.UID).Scan(&content)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read system draft: %w", err)
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET state = 'archived', archived_at = ?
WHERE agent_uid = ?
  AND state = 'published'`, now, resource.UID); err != nil {
		return nil, fmt.Errorf("archive system published definition: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (
    agent_uid, agent_id, state, dsl_content, published_at
) VALUES (?, ?, 'published', ?, ?)`, resource.UID, resource.Key, content, now)
	if err != nil {
		return nil, fmt.Errorf("insert system published definition: %w", err)
	}
	if err := writeAuditEvent(ctx, tx, scope, "system_agent.publish", resource.UID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit system publish: %w", err)
	}
	recordID, _ := result.LastInsertId()
	var definition model.AgentDefinition
	if err := json.Unmarshal(content, &definition); err != nil {
		return nil, fmt.Errorf("decode system published definition: %w", err)
	}
	return &model.DefinitionRecord{
		RecordID: fmt.Sprintf("pub_%d", recordID), AgentUID: resource.UID,
		AgentID: resource.Key, State: model.DefinitionStatePublished,
		DSLContent: definition, PublishedAt: &now,
	}, nil
}

// DraftExistsForScope checks for a manageable draft. A missing resource is
// reported as false so UpdateDraft can create a user-owned resource.
func (r *MySQLRepository) DraftExistsForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (bool, error) {
	resource, err := r.resolveAgent(ctx, r.db, scope, agentRef, true, false)
	if err != nil {
		if errors.Is(err, tenancy.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	var exists int
	err = r.db.QueryRowContext(ctx, `
SELECT 1
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1`, resource.UID).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check scoped draft exists: %w", err)
	}
	return true, nil
}

// UpdateDraftForScope updates a manageable draft or creates a user-owned Agent
// resource when the key does not exist in the caller's scope.
func (r *MySQLRepository) UpdateDraftForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
	definition model.AgentDefinition,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin draft update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	created := false
	resource, err := r.resolveAgent(ctx, tx, scope, agentRef, true, true)
	if errors.Is(err, tenancy.ErrNotFound) {
		resource, err = r.createUserAgent(ctx, tx, scope, agentRef)
		created = err == nil
	}
	if err != nil {
		return err
	}
	definition.ID = resource.Key
	content, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("marshal definition: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET dsl_content = ?
WHERE agent_uid = ?
  AND state = 'draft'`, content, resource.UID)
	if err != nil {
		return fmt.Errorf("update scoped draft: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated scoped drafts: %w", err)
	}
	if rows == 0 {
		var exists int
		err = tx.QueryRowContext(ctx, `
SELECT 1
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1`, resource.UID).Scan(&exists)
		if err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("check unchanged scoped draft: %w", err)
		}
		if err == sql.ErrNoRows {
			_, err = tx.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (agent_uid, agent_id, state, dsl_content)
VALUES (?, ?, 'draft', ?)`, resource.UID, resource.Key, content)
			if err != nil {
				return fmt.Errorf("insert scoped draft: %w", err)
			}
		}
	}
	action := "agent.update_draft"
	if created {
		action = "agent.create"
	}
	if err := writeAuditEvent(ctx, tx, scope, action, resource.UID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit draft update: %w", err)
	}
	return nil
}

// PublishForScope serializes publication on the resource row so concurrent
// requests cannot leave more than one current published definition.
func (r *MySQLRepository) PublishForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) (*model.DefinitionRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin scoped publish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	resource, err := r.resolveAgent(ctx, tx, scope, agentRef, true, true)
	if err != nil {
		return nil, err
	}

	var content []byte
	err = tx.QueryRowContext(ctx, `
SELECT dsl_content
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1
FOR UPDATE`, resource.UID).Scan(&content)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read scoped draft: %w", err)
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET state = 'archived', archived_at = ?
WHERE agent_uid = ?
  AND state = 'published'`, now, resource.UID); err != nil {
		return nil, fmt.Errorf("archive scoped published definition: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (
    agent_uid, agent_id, state, dsl_content, published_at
) VALUES (?, ?, 'published', ?, ?)`, resource.UID, resource.Key, content, now)
	if err != nil {
		return nil, fmt.Errorf("insert scoped published definition: %w", err)
	}
	if err := writeAuditEvent(ctx, tx, scope, "agent.publish", resource.UID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit scoped publish: %w", err)
	}
	recordID, _ := result.LastInsertId()
	var definition model.AgentDefinition
	if err := json.Unmarshal(content, &definition); err != nil {
		return nil, fmt.Errorf("decode scoped published definition: %w", err)
	}
	return &model.DefinitionRecord{
		RecordID: fmt.Sprintf("pub_%d", recordID), AgentUID: resource.UID,
		AgentID: resource.Key, State: model.DefinitionStatePublished,
		DSLContent: definition, PublishedAt: &now,
	}, nil
}

// ListVersionsForScope returns versions only after resolving an editable
// resource through the caller's tenant scope.
func (r *MySQLRepository) ListVersionsForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) ([]model.DefinitionRecord, error) {
	resource, err := r.resolveAgent(ctx, r.db, scope, agentRef, true, false)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, agent_uid, agent_id, state, published_at, archived_at
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state IN ('published', 'archived')
ORDER BY published_at DESC, id DESC`, resource.UID)
	if err != nil {
		return nil, fmt.Errorf("list scoped versions: %w", err)
	}
	defer rows.Close()
	var records []model.DefinitionRecord
	for rows.Next() {
		var id int64
		var record model.DefinitionRecord
		if err := rows.Scan(
			&id, &record.AgentUID, &record.AgentID, &record.State,
			&record.PublishedAt, &record.ArchivedAt,
		); err != nil {
			return nil, fmt.Errorf("scan scoped version: %w", err)
		}
		record.RecordID = fmt.Sprintf("rec_%d", id)
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scoped versions: %w", err)
	}
	return records, nil
}

// RollbackForScope copies one version into the manageable draft.
func (r *MySQLRepository) RollbackForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
	recordID string,
) error {
	var id int64
	if _, err := fmt.Sscanf(recordID, "rec_%d", &id); err != nil {
		return fmt.Errorf("invalid record_id format: %s", recordID)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin scoped rollback: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	resource, err := r.resolveAgent(ctx, tx, scope, agentRef, true, true)
	if err != nil {
		return err
	}
	var content []byte
	err = tx.QueryRowContext(ctx, `
SELECT dsl_content
FROM ontofly_agent_definitions
WHERE id = ?
  AND agent_uid = ?
  AND state IN ('published', 'archived')`, id, resource.UID).Scan(&content)
	if err == sql.ErrNoRows {
		return tenancy.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read scoped rollback version: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET dsl_content = ?
WHERE agent_uid = ?
  AND state = 'draft'`, content, resource.UID)
	if err != nil {
		return fmt.Errorf("update scoped rollback draft: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count scoped rollback drafts: %w", err)
	}
	if rows == 0 {
		var exists int
		err := tx.QueryRowContext(ctx, `
SELECT 1
FROM ontofly_agent_definitions
WHERE agent_uid = ?
  AND state = 'draft'
LIMIT 1`, resource.UID).Scan(&exists)
		if err == sql.ErrNoRows {
			return tenancy.ErrConflict
		}
		if err != nil {
			return fmt.Errorf("check unchanged rollback draft: %w", err)
		}
	}
	if err := writeAuditEvent(ctx, tx, scope, "agent.rollback", resource.UID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit scoped rollback: %w", err)
	}
	return nil
}

// ArchiveForScope archives a manageable Agent resource without deleting its
// definition history.
func (r *MySQLRepository) ArchiveForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
	agentRef string,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Agent archive: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	resource, err := r.resolveAgent(ctx, tx, scope, agentRef, true, true)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
UPDATE ontofly_agents
SET status = 'archived',
    deleted_at = CURRENT_TIMESTAMP(6),
    lock_version = lock_version + 1
WHERE agent_uid = ?
  AND status = 'active'`, resource.UID)
	if err != nil {
		return fmt.Errorf("archive Agent resource: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count archived Agent resources: %w", err)
	}
	if rows != 1 {
		return tenancy.ErrConflict
	}
	if err := writeAuditEvent(ctx, tx, scope, "agent.archive", resource.UID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Agent archive: %w", err)
	}
	return nil
}

// ListAgentsForScope returns system Agents plus resources visible in the
// caller's ownership or administrative scope.
func (r *MySQLRepository) ListAgentsForScope(
	ctx context.Context,
	scope tenancy.AccessScope,
) ([]model.AgentSummary, error) {
	predicate, args, err := accessPredicate(scope, false)
	if err != nil {
		return nil, err
	}
	query := `
SELECT
    resources.agent_uid,
    resources.agent_key,
    definitions.state,
    JSON_LENGTH(definitions.dsl_content, '$.nodes') AS node_count,
    definitions.published_at
FROM ontofly_agents AS resources
JOIN ontofly_agent_definitions AS definitions
  ON definitions.agent_uid = resources.agent_uid
WHERE (` + predicate + `)
  AND resources.status = 'active'
  AND definitions.state IN ('draft', 'published')
ORDER BY resources.agent_key, resources.agent_uid, definitions.state`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list scoped Agents: %w", err)
	}
	defer rows.Close()
	byUID := map[string]*model.AgentSummary{}
	var order []string
	for rows.Next() {
		var uid, key, state string
		var nodeCount sql.NullInt64
		var publishedAt *time.Time
		if err := rows.Scan(&uid, &key, &state, &nodeCount, &publishedAt); err != nil {
			return nil, fmt.Errorf("scan scoped Agent summary: %w", err)
		}
		summary, exists := byUID[uid]
		if !exists {
			summary = &model.AgentSummary{AgentUID: uid, AgentID: key}
			byUID[uid] = summary
			order = append(order, uid)
		}
		if nodeCount.Valid {
			summary.NodeCount = int(nodeCount.Int64)
		}
		if state == model.DefinitionStateDraft {
			summary.HasDraft = true
			summary.State = model.DefinitionStateDraft
		} else {
			summary.HasPublished = true
			summary.State = model.DefinitionStatePublished
			summary.PublishedAt = publishedAt
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scoped Agent summaries: %w", err)
	}
	results := make([]model.AgentSummary, 0, len(order))
	for _, uid := range order {
		results = append(results, *byUID[uid])
	}
	return results, nil
}

type agentQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (r *MySQLRepository) resolveAgent(
	ctx context.Context,
	db agentQueryer,
	scope tenancy.AccessScope,
	agentRef string,
	write bool,
	lock bool,
) (agentResource, error) {
	if agentRef == "" {
		return agentResource{}, tenancy.ErrNotFound
	}
	predicate, args, err := accessPredicate(scope, write)
	if err != nil {
		return agentResource{}, err
	}
	query := `
SELECT agent_uid, agent_key, owner_type, owner_id, organization_id
FROM ontofly_agents
WHERE (agent_uid = ? OR agent_key = ?)
  AND status = 'active'
  AND (` + predicate + `)
ORDER BY CASE WHEN agent_uid = ? THEN 0 ELSE 1 END, agent_uid
LIMIT 2`
	if lock {
		query += " FOR UPDATE"
	}
	queryArgs := []any{agentRef, agentRef}
	queryArgs = append(queryArgs, args...)
	queryArgs = append(queryArgs, agentRef)
	rows, err := db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return agentResource{}, fmt.Errorf("resolve scoped Agent: %w", err)
	}
	defer rows.Close()
	var matches []agentResource
	for rows.Next() {
		var current agentResource
		if err := rows.Scan(
			&current.UID,
			&current.Key,
			&current.OwnerType,
			&current.OwnerID,
			&current.OrganizationID,
		); err != nil {
			return agentResource{}, fmt.Errorf("scan scoped Agent: %w", err)
		}
		matches = append(matches, current)
	}
	if err := rows.Err(); err != nil {
		return agentResource{}, fmt.Errorf("iterate scoped Agent matches: %w", err)
	}
	switch len(matches) {
	case 0:
		return agentResource{}, tenancy.ErrNotFound
	case 1:
		return matches[0], nil
	default:
		if matches[0].UID == agentRef {
			return matches[0], nil
		}
		return agentResource{}, tenancy.ErrConflict
	}
}

func (r *MySQLRepository) resolveSystemAgent(
	ctx context.Context,
	db agentQueryer,
	agentRef string,
	lock bool,
) (agentResource, error) {
	if agentRef == "" {
		return agentResource{}, tenancy.ErrNotFound
	}
	query := `
SELECT agent_uid, agent_key, owner_type, owner_id, organization_id
FROM ontofly_agents
WHERE (agent_uid = ? OR agent_key = ?)
  AND owner_type = 'system'
  AND scope_key = 'system'
  AND status = 'active'
ORDER BY CASE WHEN agent_uid = ? THEN 0 ELSE 1 END
LIMIT 1`
	if lock {
		query += " FOR UPDATE"
	}
	rows, err := db.QueryContext(ctx, query, agentRef, agentRef, agentRef)
	if err != nil {
		return agentResource{}, fmt.Errorf("resolve system Agent: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return agentResource{}, fmt.Errorf("iterate system Agent matches: %w", err)
		}
		return agentResource{}, tenancy.ErrNotFound
	}
	var resource agentResource
	if err := rows.Scan(
		&resource.UID,
		&resource.Key,
		&resource.OwnerType,
		&resource.OwnerID,
		&resource.OrganizationID,
	); err != nil {
		return agentResource{}, fmt.Errorf("scan system Agent: %w", err)
	}
	return resource, nil
}

func (r *MySQLRepository) createUserAgent(
	ctx context.Context,
	tx *sql.Tx,
	scope tenancy.AccessScope,
	agentKey string,
) (agentResource, error) {
	if scope.Role == tenancy.RolePlatformAdmin ||
		scope.OrganizationID == "" ||
		scope.UserID == "" {
		return agentResource{}, tenancy.ErrForbidden
	}
	if isReservedAgentKey(agentKey) {
		return agentResource{}, tenancy.ErrNotFound
	}
	var uid string
	if err := tx.QueryRowContext(ctx, "SELECT UUID()").Scan(&uid); err != nil {
		return agentResource{}, fmt.Errorf("generate Agent UID: %w", err)
	}
	scopeKey := "org:" + scope.OrganizationID + ":user:" + scope.UserID
	_, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agents (
    agent_uid, agent_key, scope_key, owner_type, owner_id,
    organization_id, status, created_by
) VALUES (?, ?, ?, 'user', ?, ?, 'active', ?)`,
		uid, agentKey, scopeKey, scope.UserID, scope.OrganizationID, scope.UserID)
	if err != nil {
		if isDuplicateEntry(err) {
			return agentResource{}, tenancy.ErrConflict
		}
		return agentResource{}, fmt.Errorf("create user Agent resource: %w", err)
	}
	return agentResource{
		UID: uid, Key: agentKey, OwnerType: "user",
		OwnerID: scope.UserID, OrganizationID: scope.OrganizationID,
	}, nil
}

func accessPredicate(scope tenancy.AccessScope, write bool) (string, []any, error) {
	switch scope.Role {
	case tenancy.RoleUser:
		if scope.OrganizationID == "" || scope.UserID == "" {
			return "", nil, tenancy.ErrUnauthenticated
		}
		if write {
			return "owner_type = 'user' AND organization_id = ? AND owner_id = ?",
				[]any{scope.OrganizationID, scope.UserID}, nil
		}
		return "(owner_type = 'system' OR (owner_type = 'user' AND organization_id = ? AND owner_id = ?))",
			[]any{scope.OrganizationID, scope.UserID}, nil
	case tenancy.RoleAdmin:
		if scope.OrganizationID == "" || scope.UserID == "" {
			return "", nil, tenancy.ErrUnauthenticated
		}
		if write {
			return "owner_type = 'user' AND organization_id = ?",
				[]any{scope.OrganizationID}, nil
		}
		return "(owner_type = 'system' OR (owner_type = 'user' AND organization_id = ?))",
			[]any{scope.OrganizationID}, nil
	case tenancy.RolePlatformAdmin:
		return "1 = 1", nil, nil
	default:
		return "", nil, tenancy.ErrForbidden
	}
}

func isReservedAgentKey(agentKey string) bool {
	return agentKey == "agent-builder" || agentKey == "default-data-query-agent"
}

func isDuplicateEntry(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

type auditExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func writeAuditEvent(
	ctx context.Context,
	db auditExecer,
	scope tenancy.AccessScope,
	action string,
	resourceID string,
) error {
	_, err := db.ExecContext(ctx, `
INSERT INTO audit_events (
    event_id,
    organization_id,
    actor_user_id,
    actor_role,
    action,
    resource_type,
    resource_id,
    result,
    request_id,
    metadata
) VALUES (UUID(), ?, ?, ?, ?, 'agent', ?, 'success', ?, NULL)`,
		scope.OrganizationID,
		scope.UserID,
		scope.Role,
		action,
		resourceID,
		httpapi.RequestIDFromContext(ctx),
	)
	if err != nil {
		return fmt.Errorf("write Agent audit event: %w", err)
	}
	return nil
}

func (r *MySQLRepository) scanDefinition(ctx context.Context, query string, args ...any) (*model.AgentDefinition, error) {
	var content []byte
	err := r.db.QueryRowContext(ctx, query, args...).Scan(&content)
	if err == sql.ErrNoRows {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query definition: %w", err)
	}
	var definition model.AgentDefinition
	if err := json.Unmarshal(content, &definition); err != nil {
		return nil, fmt.Errorf("decode definition: %w", err)
	}
	return &definition, nil
}

func (r *MySQLRepository) seed(ctx context.Context) error {
	for _, seedPath := range r.seedPaths {
		if seedPath == "" {
			continue
		}
		data, err := os.ReadFile(seedPath)
		if err != nil {
			return fmt.Errorf("read seed %q: %w", seedPath, err)
		}
		var definition model.AgentDefinition
		if err := json.Unmarshal(data, &definition); err != nil {
			return fmt.Errorf("decode seed %q: %w", seedPath, err)
		}
		if err := r.seedDefinition(ctx, definition); err != nil {
			return fmt.Errorf("seed Agent %q: %w", definition.ID, err)
		}
	}
	return nil
}

func (r *MySQLRepository) seedDefinition(ctx context.Context, definition model.AgentDefinition) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin seed transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var uid string
	err = tx.QueryRowContext(ctx, `
SELECT agent_uid
FROM ontofly_agents
WHERE scope_key = 'system'
  AND agent_key = ?
LIMIT 1
FOR UPDATE`, definition.ID).Scan(&uid)
	if err == sql.ErrNoRows {
		if err := tx.QueryRowContext(ctx, "SELECT UUID()").Scan(&uid); err != nil {
			return fmt.Errorf("generate system Agent UID: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO ontofly_agents (
    agent_uid, agent_key, scope_key, owner_type, owner_id,
    organization_id, status, created_by
) VALUES (?, ?, 'system', 'system', '', '', 'active', 'seed')`, uid, definition.ID)
		if err != nil {
			return fmt.Errorf("create system Agent resource: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("find system Agent resource: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE ontofly_agent_definitions
SET agent_uid = ?
WHERE agent_id = ?
  AND agent_uid IS NULL`, uid, definition.ID); err != nil {
		return fmt.Errorf("link legacy seed definitions: %w", err)
	}
	var exists int
	err = tx.QueryRowContext(ctx, `
SELECT 1
FROM ontofly_agent_definitions
WHERE agent_uid = ?
LIMIT 1`, uid).Scan(&exists)
	if err == nil {
		return tx.Commit()
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("check seed definitions: %w", err)
	}

	content, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("marshal seed definition: %w", err)
	}
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (agent_uid, agent_id, state, dsl_content)
VALUES (?, ?, 'draft', ?)`, uid, definition.ID, content); err != nil {
		return fmt.Errorf("insert seed draft: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO ontofly_agent_definitions (
    agent_uid, agent_id, state, dsl_content, published_at
) VALUES (?, ?, 'published', ?, ?)`, uid, definition.ID, content, now); err != nil {
		return fmt.Errorf("insert seed published definition: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed transaction: %w", err)
	}
	return nil
}
